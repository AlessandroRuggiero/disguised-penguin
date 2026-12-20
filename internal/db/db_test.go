package db

import (
	"database/sql"
	"disguised-penguin/internal/models"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func withGOOS(t *testing.T, value string) func() {
	prev := goos
	goos = value
	return func() { goos = prev }
}

func TestGetDBPath_XDGDataHomeOverridesEverything(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("LOCALAPPDATA", "should-be-ignored")
	defer withGOOS(t, "windows")()

	path, err := GetDBPath()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := filepath.Join(dir, "disguised-penguin", "data.db")
	if path != want {
		t.Fatalf("expected %q, got %q", want, path)
	}
}

func TestGetDBPath_WindowsUsesLocalAppData(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", dir)
	defer withGOOS(t, "windows")()

	path, err := GetDBPath()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := filepath.Join(dir, "disguised-penguin", "data.db")
	if path != want {
		t.Fatalf("expected %q, got %q", want, path)
	}
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		t.Fatalf("expected app dir to be created: %v", err)
	}
}

func TestGetDBPath_WindowsFallsBackToHomeAppDataLocalWhenUnset(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("HOME", home)        // consulted by os.UserHomeDir on unix
	t.Setenv("USERPROFILE", home) // consulted by os.UserHomeDir on windows
	defer withGOOS(t, "windows")()

	path, err := GetDBPath()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := filepath.Join(home, "AppData", "Local", "disguised-penguin", "data.db")
	if path != want {
		t.Fatalf("expected %q, got %q", want, path)
	}
}

func TestGetDBPath_NonWindowsUsesXDGDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", home)
	defer withGOOS(t, "linux")()

	path, err := GetDBPath()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := filepath.Join(home, ".local", "share", "disguised-penguin", "data.db")
	if path != want {
		t.Fatalf("expected %q, got %q", want, path)
	}
}

// newTestStore points the store at an isolated data dir and runs migrations.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	store, err := NewStore()
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func TestInstallCLIRoundTripsExtraRunArgs(t *testing.T) {
	store := newTestStore(t)

	pkg := &models.RemotePackage{
		Image: "ghcr.io/foo/bar:latest",
		ExtraRunArgs: []models.ExtraRunArg{
			{Args: []string{"--cap-add", "SYS_PTRACE"}, Description: "attach to processes"},
		},
	}
	if err := store.InstallCLI("bar", pkg); err != nil {
		t.Fatalf("InstallCLI: %v", err)
	}

	cli, err := store.GetCliByName("bar")
	if err != nil {
		t.Fatalf("GetCliByName: %v", err)
	}
	if len(cli.ExtraRunArgs) != 1 {
		t.Fatalf("expected 1 extra run arg, got %d", len(cli.ExtraRunArgs))
	}
	if got, want := cli.ExtraRunArgs[0].String(), "--cap-add SYS_PTRACE"; got != want {
		t.Errorf("args: got %q, want %q", got, want)
	}
	if got, want := cli.ExtraRunArgs[0].Description, "attach to processes"; got != want {
		t.Errorf("description: got %q, want %q", got, want)
	}

	// Updating to a package without extra args clears them rather than
	// leaving the previously accepted ones behind.
	if err := store.UpdateCLI("bar", &models.RemotePackage{Image: pkg.Image}); err != nil {
		t.Fatalf("UpdateCLI: %v", err)
	}
	cli, err = store.GetCliByName("bar")
	if err != nil {
		t.Fatalf("GetCliByName after update: %v", err)
	}
	if len(cli.ExtraRunArgs) != 0 {
		t.Errorf("expected extra run args to be cleared, got %v", cli.ExtraRunArgs)
	}
	if raw := extraRunArgsColumn(t, store, "bar"); raw.Valid {
		t.Errorf("expected extra_run_args to be reset to NULL, got %q", raw.String)
	}
}

// extraRunArgsColumn reads the raw column so tests can tell NULL ("asked for
// nothing") apart from an empty JSON list.
func extraRunArgsColumn(t *testing.T, store *Store, name string) sql.NullString {
	t.Helper()
	var raw sql.NullString
	if err := store.db.QueryRow(`SELECT extra_run_args FROM clis WHERE name = ?`, name).Scan(&raw); err != nil {
		t.Fatalf("read extra_run_args for %q: %v", name, err)
	}
	return raw
}

func TestAddCLIHasNoExtraRunArgs(t *testing.T) {
	store := newTestStore(t)

	if err := store.AddCLI("manual", "ghcr.io/foo/manual:latest", false, false); err != nil {
		t.Fatalf("AddCLI: %v", err)
	}
	cli, err := store.GetCliByName("manual")
	if err != nil {
		t.Fatalf("GetCliByName: %v", err)
	}
	if len(cli.ExtraRunArgs) != 0 {
		t.Errorf("expected no extra run args, got %v", cli.ExtraRunArgs)
	}
	// NULL, not "[]": the column is only populated when a package asks for
	// something, which is what makes its presence meaningful.
	if raw := extraRunArgsColumn(t, store, "manual"); raw.Valid {
		t.Errorf("expected extra_run_args to be NULL, got %q", raw.String)
	}
}

func TestInstallCLIWithoutExtraRunArgsStoresNull(t *testing.T) {
	store := newTestStore(t)

	if err := store.InstallCLI("plain", &models.RemotePackage{Image: "ghcr.io/foo/plain:latest"}); err != nil {
		t.Fatalf("InstallCLI: %v", err)
	}
	if raw := extraRunArgsColumn(t, store, "plain"); raw.Valid {
		t.Errorf("expected extra_run_args to be NULL, got %q", raw.String)
	}
}

// Several dp processes starting on a new database must not apply a migration twice.
func TestConcurrentFirstStart(t *testing.T) {
	for round := 0; round < 5; round++ {
		t.Setenv("XDG_DATA_HOME", t.TempDir())
		errs := make(chan error, 8)
		for i := 0; i < cap(errs); i++ {
			go func() {
				store, err := NewStore()
				if err == nil {
					store.Close()
				}
				errs <- err
			}()
		}
		for i := 0; i < cap(errs); i++ {
			if err := <-errs; err != nil {
				t.Errorf("NewStore: %v", err)
			}
		}
	}
}

// A database created before 003 must gain the column and read back as empty,
// not fail every query.
func TestMigrationAddsExtraRunArgsToExistingDB(t *testing.T) {
	dataHome := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dataHome)
	dbPath, err := GetDBPath()
	if err != nil {
		t.Fatalf("GetDBPath: %v", err)
	}

	// Stand up a v1-era database: the initial schema, no extra_run_args.
	old, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	initSQL, err := migrationFiles.ReadFile("migrations/001_init.sql")
	if err != nil {
		t.Fatalf("read 001: %v", err)
	}
	if _, err := old.Exec(string(initSQL)); err != nil {
		t.Fatalf("apply 001: %v", err)
	}
	if _, err := old.Exec(`PRAGMA user_version = 1;`); err != nil {
		t.Fatalf("set user_version: %v", err)
	}
	if _, err := old.Exec(`INSERT INTO clis (name, container_name, config_mounts, port_mappings) VALUES ('legacy', 'img', '{}', '{}')`); err != nil {
		t.Fatalf("seed legacy row: %v", err)
	}
	if err := old.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	store, err := NewStore()
	if err != nil {
		t.Fatalf("NewStore (migrating): %v", err)
	}
	defer store.Close()

	cli, err := store.GetCliByName("legacy")
	if err != nil {
		t.Fatalf("GetCliByName: %v", err)
	}
	if len(cli.ExtraRunArgs) != 0 {
		t.Errorf("expected no extra run args on a migrated row, got %v", cli.ExtraRunArgs)
	}
}

func TestSettingsDefaultAndRoundTrip(t *testing.T) {
	store := newTestStore(t)

	// Seeded by migration 004.
	got, err := store.GetSetting(models.SettingAliasMode)
	if err != nil {
		t.Fatalf("GetSetting: %v", err)
	}
	if got != int(models.AliasNone) {
		t.Fatalf("alias_mode default: got %d, want %d", got, models.AliasNone)
	}

	for _, want := range []models.AliasMode{models.AliasAll, models.AliasSome} {
		if err := store.SetSetting(models.SettingAliasMode, int(want)); err != nil {
			t.Fatalf("SetSetting(%d): %v", want, err)
		}
		got, err := store.GetSetting(models.SettingAliasMode)
		if err != nil {
			t.Fatalf("GetSetting: %v", err)
		}
		if got != int(want) {
			t.Errorf("alias_mode: got %d, want %d", got, want)
		}
	}

	// A missing row falls back to the registered default.
	if _, err := store.db.Exec(`DELETE FROM settings`); err != nil {
		t.Fatalf("clear settings: %v", err)
	}
	if got, err := store.GetSetting(models.SettingAliasMode); err != nil || got != int(models.AliasNone) {
		t.Errorf("missing row: got %d, %v", got, err)
	}

	if _, err := store.GetSetting("nope"); err == nil {
		t.Errorf("expected error for unknown setting")
	}
}

func TestSetCLIAlias(t *testing.T) {
	store := newTestStore(t)

	if err := store.AddCLI("tool", "img", false, false); err != nil {
		t.Fatalf("AddCLI: %v", err)
	}
	aliasOf := func() bool {
		t.Helper()
		clis, err := store.ListCLIs()
		if err != nil || len(clis) != 1 {
			t.Fatalf("ListCLIs: %v %v", clis, err)
		}
		return clis[0].Alias
	}
	if aliasOf() {
		t.Fatalf("new CLI should not be aliased")
	}
	if n, err := store.SetCLIAlias("tool", true); err != nil || n != 1 {
		t.Fatalf("SetCLIAlias: %d, %v", n, err)
	}
	if !aliasOf() {
		t.Errorf("expected alias to be enabled")
	}
	if n, err := store.SetCLIAlias("missing", true); err != nil || n != 0 {
		t.Errorf("SetCLIAlias(missing): %d, %v", n, err)
	}
}

func TestVariantTracking(t *testing.T) {
	store := newTestStore(t)
	t0 := time.Unix(1_700_000_000, 0)

	if err := store.RecordVariantBuild("tool", "/proj/a", "img:variant-a", t0); err != nil {
		t.Fatalf("RecordVariantBuild: %v", err)
	}
	// A run before tracking existed creates the row on first use.
	if err := store.TouchVariant("tool", "/proj/b", "img:variant-b", t0.Add(time.Hour)); err != nil {
		t.Fatalf("TouchVariant (new): %v", err)
	}
	if err := store.TouchVariant("tool", "/proj/a", "img:variant-a", t0.Add(2*time.Hour)); err != nil {
		t.Fatalf("TouchVariant: %v", err)
	}
	// Rebuilding moves built_at but must keep the last run.
	if err := store.RecordVariantBuild("tool", "/proj/a", "img:variant-a", t0.Add(3*time.Hour)); err != nil {
		t.Fatalf("RecordVariantBuild (rebuild): %v", err)
	}
	// The CLI's image was renamed, so the next run uses a new tag.
	if err := store.TouchVariant("tool", "/proj/b", "img2:variant-b", t0.Add(time.Hour)); err != nil {
		t.Fatalf("TouchVariant (renamed): %v", err)
	}
	if err := store.RecordVariantBuild("other", "/proj/a", "other:variant-a", t0); err != nil {
		t.Fatalf("RecordVariantBuild (other): %v", err)
	}

	variants, err := store.ListVariants("tool")
	if err != nil {
		t.Fatalf("ListVariants: %v", err)
	}
	if len(variants) != 2 {
		t.Fatalf("expected 2 variants of tool, got %+v", variants)
	}
	a, b := variants[0], variants[1]
	if a.ProjectDir != "/proj/a" || !a.BuiltAt.Equal(t0.Add(3*time.Hour)) || !a.LastUsedAt.Equal(t0.Add(2*time.Hour)) {
		t.Errorf("variant a: got %+v", a)
	}
	if b.ProjectDir != "/proj/b" || b.Image != "img2:variant-b" || !b.BuiltAt.Equal(t0.Add(time.Hour)) || !b.LastUsedAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("variant b: got %+v", b)
	}

	all, err := store.ListVariants("")
	if err != nil || len(all) != 3 {
		t.Fatalf("ListVariants(all): %d, %v", len(all), err)
	}

	if err := store.RemoveVariant(a.ID); err != nil {
		t.Fatalf("RemoveVariant: %v", err)
	}
	if variants, _ := store.ListVariants("tool"); len(variants) != 1 || variants[0].ProjectDir != "/proj/b" {
		t.Errorf("after remove: got %+v", variants)
	}
}

func TestNeverRunVariantHasNoLastUse(t *testing.T) {
	store := newTestStore(t)
	t0 := time.Unix(1_700_000_000, 0)
	if err := store.RecordVariantBuild("tool", "/proj", "img:v", t0); err != nil {
		t.Fatalf("RecordVariantBuild: %v", err)
	}
	variants, err := store.ListVariants("")
	if err != nil || len(variants) != 1 {
		t.Fatalf("ListVariants: %v %v", variants, err)
	}
	if !variants[0].LastUsedAt.IsZero() {
		t.Errorf("expected no last use, got %v", variants[0].LastUsedAt)
	}
	if !variants[0].LastActivity().Equal(t0) {
		t.Errorf("LastActivity should fall back to the build time, got %v", variants[0].LastActivity())
	}
}

func TestAppFlagRoundTrips(t *testing.T) {
	store := newTestStore(t)

	if err := store.InstallCLI("gui", &models.RemotePackage{Image: "img", App: true}); err != nil {
		t.Fatalf("InstallCLI: %v", err)
	}
	if err := store.AddCLI("manual", "img", true, false); err != nil {
		t.Fatalf("AddCLI: %v", err)
	}
	if err := store.InstallCLI("plain", &models.RemotePackage{Image: "img"}); err != nil {
		t.Fatalf("InstallCLI: %v", err)
	}
	for name, want := range map[string]bool{"gui": true, "manual": true, "plain": false} {
		cli, err := store.GetCliByName(name)
		if err != nil {
			t.Fatalf("GetCliByName(%s): %v", name, err)
		}
		if cli.App != want {
			t.Errorf("%s: App = %v, want %v", name, cli.App, want)
		}
	}

	// An update to a package that dropped the flag clears it.
	if err := store.UpdateCLI("gui", &models.RemotePackage{Image: "img"}); err != nil {
		t.Fatalf("UpdateCLI: %v", err)
	}
	clis, err := store.ListCLIs()
	if err != nil {
		t.Fatalf("ListCLIs: %v", err)
	}
	for _, c := range clis {
		if want := c.Name == "manual"; c.App != want {
			t.Errorf("ListCLIs %s: App = %v, want %v", c.Name, c.App, want)
		}
	}
}

func TestAudioFlagRoundTrips(t *testing.T) {
	store := newTestStore(t)

	if err := store.InstallCLI("player", &models.RemotePackage{Image: "img", App: true, Audio: true}); err != nil {
		t.Fatalf("InstallCLI: %v", err)
	}
	if err := store.AddCLI("manual", "img", true, true); err != nil {
		t.Fatalf("AddCLI: %v", err)
	}
	for _, name := range []string{"player", "manual"} {
		cli, err := store.GetCliByName(name)
		if err != nil {
			t.Fatalf("GetCliByName(%s): %v", name, err)
		}
		if !cli.Audio {
			t.Errorf("%s: Audio = false, want true", name)
		}
	}

	// An update to a package that dropped the flag clears it.
	if err := store.UpdateCLI("player", &models.RemotePackage{Image: "img", App: true}); err != nil {
		t.Fatalf("UpdateCLI: %v", err)
	}
	clis, err := store.ListCLIs()
	if err != nil {
		t.Fatalf("ListCLIs: %v", err)
	}
	for _, c := range clis {
		if want := c.Name == "manual"; c.Audio != want {
			t.Errorf("ListCLIs %s: Audio = %v, want %v", c.Name, c.Audio, want)
		}
	}
}

func TestVariantAudioConsent(t *testing.T) {
	store := newTestStore(t)
	t0 := time.Unix(1_700_000_000, 0)
	check := func(when, project string, want bool) {
		t.Helper()
		got, err := store.VariantAudioAccepted("tool", project)
		if err != nil || got != want {
			t.Errorf("%s: got %v, %v; want %v", when, got, err, want)
		}
	}

	check("untracked", "/proj/a", false)
	for _, p := range []string{"/proj/a", "/proj/b"} {
		if err := store.RecordVariantBuild("tool", p, "img", t0); err != nil {
			t.Fatal(err)
		}
	}
	check("built, never asked", "/proj/a", false)
	if err := store.SetVariantAudio("tool", "/proj/a", true); err != nil {
		t.Fatal(err)
	}
	// Rebuilds ('dp update --variants') and runs keep the answer.
	if err := store.RecordVariantBuild("tool", "/proj/a", "img2", t0); err != nil {
		t.Fatal(err)
	}
	if err := store.TouchVariant("tool", "/proj/a", "img2", t0); err != nil {
		t.Fatal(err)
	}
	check("accepted", "/proj/a", true)
	check("another project", "/proj/b", false)
}
