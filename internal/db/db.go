package db

import (
	"context"
	"database/sql"
	"disguised-penguin/internal/models"
	"disguised-penguin/internal/remote"
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// goos is a var (rather than a direct runtime.GOOS reference) so tests can
// override it to exercise OS-specific branches regardless of the host OS.
var goos = runtime.GOOS

type Store struct {
	db     *sql.DB
	dbPath string
}

func GetDBPath() (string, error) {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if goos == "windows" {
			dataHome = os.Getenv("LOCALAPPDATA")
			if dataHome == "" {
				dataHome = filepath.Join(home, "AppData", "Local")
			}
		} else {
			dataHome = filepath.Join(home, ".local", "share")
		}
	}

	appDir := filepath.Join(dataHome, "disguised-penguin")
	if err := os.MkdirAll(appDir, 0755); err != nil {
		return "", err
	}

	return filepath.Join(appDir, "data.db"), nil
}

func NewStore() (*Store, error) {
	dbPath, err := GetDBPath()
	if err != nil {
		return nil, fmt.Errorf("could not get DB path: %w", err)
	}

	// busy_timeout: wait for another dp process's write instead of failing.
	db, err := sql.Open("sqlite", dbPath+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("failed to open DB: %w", err)
	}

	store := &Store{db: db, dbPath: dbPath}
	if err := store.RunMigrations(); err != nil {
		store.Close()
		return nil, err
	}

	return store, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

type migration struct {
	version int
	name    string
}

// listMigrations returns the embedded migrations in version order.
func listMigrations() ([]migration, error) {
	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		return nil, fmt.Errorf("failed to read migrations directory: %w", err)
	}

	var migrations []migration
	for _, entry := range entries {
		prefix, _, found := strings.Cut(entry.Name(), "_")
		if !found {
			continue
		}
		version, err := strconv.Atoi(prefix)
		if err != nil {
			return nil, fmt.Errorf("invalid migration file prefix (must be integer): %s", entry.Name())
		}
		migrations = append(migrations, migration{version, entry.Name()})
	}
	sort.Slice(migrations, func(i, j int) bool {
		return migrations[i].version < migrations[j].version
	})
	return migrations, nil
}

func (s *Store) RunMigrations() error {
	migrations, err := listMigrations()
	if err != nil {
		return err
	}

	var currentVersion int
	if err := s.db.QueryRow("PRAGMA user_version;").Scan(&currentVersion); err != nil {
		return fmt.Errorf("failed to check current db version: %w", err)
	}
	if len(migrations) == 0 || migrations[len(migrations)-1].version <= currentVersion {
		return nil
	}

	// IMMEDIATE takes the write lock up front, so of several dp processes
	// starting at once only one migrates and the others wait for it. It needs
	// a single connection, since database/sql's own Begin can't ask for it.
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("failed to open DB connection: %w", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("failed to lock db for migration: %w", err)
	}
	defer conn.ExecContext(ctx, "ROLLBACK") // does nothing after the COMMIT

	// Read again: another process may have migrated while this one waited.
	if err := conn.QueryRowContext(ctx, "PRAGMA user_version;").Scan(&currentVersion); err != nil {
		return fmt.Errorf("failed to check current db version: %w", err)
	}
	for _, m := range migrations {
		if m.version <= currentVersion {
			continue
		}
		content, err := migrationFiles.ReadFile(path.Join("migrations", m.name))
		if err != nil {
			return fmt.Errorf("failed to read migration %s: %w", m.name, err)
		}
		if _, err := conn.ExecContext(ctx, string(content)); err != nil {
			return fmt.Errorf("failed to apply migration %s: %w", m.name, err)
		}
		if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d;", m.version)); err != nil {
			return fmt.Errorf("failed to update db version after migration %s: %w", m.name, err)
		}
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("failed to commit migrations: %w", err)
	}
	return nil
}

func (s *Store) GetCliByName(name string) (*models.CLI, error) {
	var cli models.CLI
	var configMountsStr string
	var portMappingsStr string
	var extraRunArgsStr sql.NullString
	err := s.db.QueryRow(`SELECT id, name, container_name, config_mounts, port_mappings, extra_run_args, app, audio FROM clis WHERE name = ?`, name).Scan(&cli.ID, &cli.Name, &cli.Image, &configMountsStr, &portMappingsStr, &extraRunArgsStr, &cli.App, &cli.Audio)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("CLI '%s' not found in database.\nSuggestion: Use 'dp list' to see available CLIs or 'dp install %s' to install it from the remote repository", name, name)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query CLI: %w", err)
	}
	if err := json.Unmarshal([]byte(configMountsStr), &cli.ConfigMounts); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config mounts: %w", err)
	}
	if err := json.Unmarshal([]byte(portMappingsStr), &cli.PortMappings); err != nil {
		return nil, fmt.Errorf("failed to unmarshal port mappings: %w", err)
	}
	// NULL is the normal case (the package asked for nothing extra)
	if extraRunArgsStr.Valid && extraRunArgsStr.String != "" {
		if err := json.Unmarshal([]byte(extraRunArgsStr.String), &cli.ExtraRunArgs); err != nil {
			return nil, fmt.Errorf("failed to unmarshal extra run args: %w", err)
		}
	}
	return &cli, nil
}

func (s *Store) AddCLI(name, image string, app, audio bool) error {
	_, err := s.db.Exec(`INSERT INTO clis (name, container_name, config_mounts, port_mappings, app, audio) VALUES (?, ?, ?, ?, ?, ?)`, name, image, "{}", "{}", app, audio)
	return err
}

func (s *Store) RemoveCLI(name string) (int64, error) {
	result, err := s.db.Exec(`DELETE FROM clis WHERE name = ?`, name)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func marshalPackage(pkg *models.RemotePackage) (configMounts, portMappings string, extraRunArgs sql.NullString, err error) {
	configMountsBytes, err := json.Marshal(pkg.ConfigMounts)
	if err != nil {
		return "", "", extraRunArgs, fmt.Errorf("failed to marshal config mounts: %w", err)
	}
	portMappingsBytes, err := json.Marshal(pkg.PortMappings)
	if err != nil {
		return "", "", extraRunArgs, fmt.Errorf("failed to marshal port mappings: %w", err)
	}
	if len(pkg.ExtraRunArgs) > 0 {
		extraRunArgsBytes, err := json.Marshal(pkg.ExtraRunArgs)
		if err != nil {
			return "", "", extraRunArgs, fmt.Errorf("failed to marshal extra run args: %w", err)
		}
		extraRunArgs = sql.NullString{String: string(extraRunArgsBytes), Valid: true}
	}
	return string(configMountsBytes), string(portMappingsBytes), extraRunArgs, nil
}

func (s *Store) InstallCLI(name string, pkg *models.RemotePackage) error {
	configMounts, portMappings, extraRunArgs, err := marshalPackage(pkg)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO clis (name, container_name, config_mounts, port_mappings, extra_run_args, app, audio) VALUES (?, ?, ?, ?, ?, ?, ?)`, name, pkg.Image, configMounts, portMappings, extraRunArgs, pkg.App, pkg.Audio)
	return err
}

func (s *Store) EraseDB() error {
	s.Close()
	return os.Remove(s.dbPath)
}

func (s *Store) ListCLIs() ([]models.CLI, error) {
	rows, err := s.db.Query(`SELECT name, container_name, alias, app, audio FROM clis`)
	if err != nil {
		return nil, fmt.Errorf("failed to query CLIs: %w", err)
	}
	defer rows.Close()

	var clis []models.CLI
	for rows.Next() {
		var name, image string
		var alias, app, audio bool
		if err := rows.Scan(&name, &image, &alias, &app, &audio); err != nil {
			return nil, fmt.Errorf("failed to scan row: %w", err)
		}
		clis = append(clis, models.CLI{Name: name, Image: image, Alias: alias, App: app, Audio: audio})
	}
	return clis, nil
}

func (s *Store) SetCLIAlias(name string, enabled bool) (int64, error) {
	result, err := s.db.Exec(`UPDATE clis SET alias = ? WHERE name = ?`, enabled, name)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// GetSetting returns the stored value, or the setting's default if no row exists.
func (s *Store) GetSetting(key models.SettingKey) (int, error) {
	def, ok := models.LookupSetting(string(key))
	if !ok {
		return 0, fmt.Errorf("unknown setting '%s'", key)
	}
	var value int
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, string(key)).Scan(&value)
	if err == sql.ErrNoRows {
		return def.Default, nil
	}
	if err != nil {
		return 0, fmt.Errorf("failed to query setting '%s': %w", key, err)
	}
	return value, nil
}

func (s *Store) SetSetting(key models.SettingKey, value int) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, string(key), value)
	return err
}

func (s *Store) GetRegistryByRegex(pattern string) ([]models.RemoteRegistry, error) {
	// examples: "def*" to match all registries starting with "def", "*hub" to match all registries ending with "hub", "*repo*" to match all registries containing "repo"
	rows, err := s.db.Query(`SELECT uri, registry_type, priority, name FROM registries WHERE name GLOB ?`, pattern)
	if err != nil {
		return nil, fmt.Errorf("failed to query registries: %w", err)
	}
	defer rows.Close()

	var registries []models.RemoteRegistry
	for rows.Next() {
		var uri, registryTypeStr, name string
		var priority int
		if err := rows.Scan(&uri, &registryTypeStr, &priority, &name); err != nil {
			return nil, fmt.Errorf("failed to scan row: %w", err)
		}
		registryType := models.RegistryType(registryTypeStr)
		registries = append(registries, models.RemoteRegistry{URI: uri, RegistryType: registryType, Priority: priority, Name: name})
	}
	return registries, nil
}

func (s *Store) ListRegistries() ([]models.RemoteRegistry, error) {
	rows, err := s.db.Query(`SELECT uri, registry_type, priority, name FROM registries ORDER BY priority DESC`)
	if err != nil {
		return nil, fmt.Errorf("failed to query registries: %w", err)
	}
	defer rows.Close()

	var registries []models.RemoteRegistry
	for rows.Next() {
		var uri, registryTypeStr, name string
		var priority int
		if err := rows.Scan(&uri, &registryTypeStr, &priority, &name); err != nil {
			return nil, fmt.Errorf("failed to scan row: %w", err)
		}
		registryType := models.RegistryType(registryTypeStr)
		registries = append(registries, models.RemoteRegistry{URI: uri, RegistryType: registryType, Priority: priority, Name: name})
	}
	return registries, nil
}

func (s *Store) SearchRemotePackageByName(name string) (*models.RemotePackage, bool, error) {
	registries, err := s.ListRegistries()
	if err != nil {
		return nil, false, fmt.Errorf("failed to get remote registries: %w", err)
	}

	for _, registry := range registries {
		pkgs, err := remote.GetRemotePackages(registry)
		if err != nil {
			fmt.Printf("Warning: Failed to fetch packages from registry %s: %v\n", registry.URI, err)
			continue
		}
		if pkg, exists := pkgs[name]; exists {
			return &pkg, true, nil
		}
	}
	return nil, false, fmt.Errorf("package '%s' not found in any remote registry", name)
}

func (s *Store) RemoveRegistry(uri string) (int64, error) {
	result, err := s.db.Exec(`DELETE FROM registries WHERE uri = ?`, uri)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (s *Store) AddRegistry(uri string, registryType models.RegistryType, priority int, name string) error {
	_, err := s.db.Exec(`INSERT INTO registries (uri, registry_type, priority, name) VALUES (?, ?, ?, ?)`, uri, string(registryType), priority, name)
	return err
}

func (s *Store) UpdateCLI(name string, pkg *models.RemotePackage) error {
	configMounts, portMappings, extraRunArgs, err := marshalPackage(pkg)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE clis SET container_name = ?, config_mounts = ?, port_mappings = ?, extra_run_args = ?, app = ?, audio = ? WHERE name = ?`, pkg.Image, configMounts, portMappings, extraRunArgs, pkg.App, pkg.Audio, name)
	return err
}

func (s *Store) GetWorkspaceByName(name string) (*models.Workspace, bool, error) {
	var workspace models.Workspace
	err := s.db.QueryRow(`SELECT id, name FROM workspaces WHERE name = ?`, name).Scan(&workspace.ID, &workspace.Name)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("failed to query workspace: %w", err)
	}
	return &workspace, true, nil
}

func (s *Store) AddWorkspace(name string) error {
	_, err := s.db.Exec(`INSERT INTO workspaces (name) VALUES (?)`, name)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return fmt.Errorf("workspace '%s' already exists", name)
		}
		return err
	}
	return nil
}

func (s *Store) RemoveWorkspace(name string) (bool, error) {
	result, err := s.db.Exec(`DELETE FROM workspaces WHERE name = ?`, name)
	if err != nil {
		return false, err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return rowsAffected > 0, nil
}

func (s *Store) ListWorkspaces() ([]models.Workspace, error) {
	rows, err := s.db.Query(`SELECT id, name FROM workspaces`)
	if err != nil {
		return nil, fmt.Errorf("failed to query workspaces: %w", err)
	}
	defer rows.Close()

	var workspaces []models.Workspace
	for rows.Next() {
		var ws models.Workspace
		if err := rows.Scan(&ws.ID, &ws.Name); err != nil {
			return nil, fmt.Errorf("failed to scan workspace row: %w", err)
		}
		workspaces = append(workspaces, ws)
	}
	return workspaces, nil
}

func (s *Store) GetMountProtections(workspaceID int) ([]models.MountProtection, error) {
	rows, err := s.db.Query(`SELECT id, workspace_id, mount_path, permission FROM mount_protection WHERE workspace_id = ?`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("failed to query mount protections: %w", err)
	}
	defer rows.Close()

	var protections []models.MountProtection
	for rows.Next() {
		var mp models.MountProtection
		if err := rows.Scan(&mp.ID, &mp.WorkspaceID, &mp.MountPath, &mp.Permission); err != nil {
			return nil, fmt.Errorf("failed to scan mount protection row: %w", err)
		}
		protections = append(protections, mp)
	}
	return protections, nil
}

// AddMountProtection records a protection for a path within a workspace.
// Re-protecting an existing path updates its permission (the workspace_id +
// mount_path pair is unique), so callers can change a mode without removing first.
func (s *Store) AddMountProtection(workspaceID int, mountPath, permission string) error {
	_, err := s.db.Exec(
		`INSERT INTO mount_protection (workspace_id, mount_path, permission) VALUES (?, ?, ?)
		 ON CONFLICT(workspace_id, mount_path) DO UPDATE SET permission = excluded.permission`,
		workspaceID, mountPath, permission,
	)
	return err
}

func (s *Store) RemoveMountProtection(workspaceID int, mountPath string) (bool, error) {
	result, err := s.db.Exec(`DELETE FROM mount_protection WHERE workspace_id = ? AND mount_path = ?`, workspaceID, mountPath)
	if err != nil {
		return false, err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return rowsAffected > 0, nil
}

// Keeps last_used_at: a rebuild isn't a use.
func (s *Store) RecordVariantBuild(cliName, projectDir, image string, at time.Time) error {
	_, err := s.db.Exec(`INSERT INTO variants (cli_name, project_dir, image, built_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(cli_name, project_dir) DO UPDATE SET image = excluded.image, built_at = excluded.built_at`,
		cliName, projectDir, image, at.Unix())
	return err
}

// Also creates the row for variants built before tracking existed.
func (s *Store) TouchVariant(cliName, projectDir, image string, at time.Time) error {
	_, err := s.db.Exec(`INSERT INTO variants (cli_name, project_dir, image, built_at, last_used_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(cli_name, project_dir) DO UPDATE SET image = excluded.image, last_used_at = excluded.last_used_at`,
		cliName, projectDir, image, at.Unix(), at.Unix())
	return err
}

// An empty cliName lists all variants.
func (s *Store) ListVariants(cliName string) ([]models.TrackedVariant, error) {
	rows, err := s.db.Query(`SELECT id, cli_name, project_dir, image, built_at, last_used_at FROM variants
		WHERE ? = '' OR cli_name = ? ORDER BY cli_name, project_dir`, cliName, cliName)
	if err != nil {
		return nil, fmt.Errorf("failed to query variants: %w", err)
	}
	defer rows.Close()

	var variants []models.TrackedVariant
	for rows.Next() {
		var v models.TrackedVariant
		var builtAt int64
		var lastUsedAt sql.NullInt64
		if err := rows.Scan(&v.ID, &v.CLIName, &v.ProjectDir, &v.Image, &builtAt, &lastUsedAt); err != nil {
			return nil, fmt.Errorf("failed to scan variant: %w", err)
		}
		v.BuiltAt = time.Unix(builtAt, 0)
		if lastUsedAt.Valid {
			v.LastUsedAt = time.Unix(lastUsedAt.Int64, 0)
		}
		variants = append(variants, v)
	}
	return variants, rows.Err()
}

func (s *Store) RemoveVariant(id int) error {
	_, err := s.db.Exec(`DELETE FROM variants WHERE id = ?`, id)
	return err
}

// VariantAudioAccepted reports whether the user accepted giving this project's
// variant audio. Kept here rather than in .dp, which comes with the repo.
func (s *Store) VariantAudioAccepted(cliName, projectDir string) (bool, error) {
	var accepted bool
	err := s.db.QueryRow(`SELECT audio_accepted FROM variants WHERE cli_name = ? AND project_dir = ?`, cliName, projectDir).Scan(&accepted)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return accepted, err
}

func (s *Store) SetVariantAudio(cliName, projectDir string, accepted bool) error {
	_, err := s.db.Exec(`UPDATE variants SET audio_accepted = ? WHERE cli_name = ? AND project_dir = ?`, accepted, cliName, projectDir)
	return err
}
