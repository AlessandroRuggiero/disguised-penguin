package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"disguised-penguin/internal/container"
	"disguised-penguin/internal/db"
	"disguised-penguin/internal/models"
)

func writeVariants(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".dp"), 0755); err != nil {
		t.Fatalf("failed to create .dp: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".dp", "variants.json"), []byte(content), 0644); err != nil {
		t.Fatalf("failed to write variants.json: %v", err)
	}
	return dir
}

func TestLoadVariantsMissingFile(t *testing.T) {
	got, err := loadVariants(t.TempDir())
	if err != nil {
		t.Fatalf("expected no error for a missing file, got %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected no variants, got %v", got)
	}
}

func TestLoadVariants(t *testing.T) {
	dir := writeVariants(t, `{
		"variants": {
			"claude": {
				"build_file": "Dockerfile.dev",
				"local_mounts": {"./secrets": "/secrets"}
			},
			"opencode": {
				"build_file": "Dockerfile.opencode",
				"cuda": true,
				"audio": true
			}
		}
	}`)

	got, err := loadVariants(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 variants, got %v", got)
	}
	v, ok := got["claude"]
	if !ok {
		t.Fatalf("expected a variant keyed by 'claude', got %v", got)
	}
	if v.BuildFile != "Dockerfile.dev" {
		t.Errorf("unexpected build file: %+v", v)
	}
	if v.LocalMounts["./secrets"] != "/secrets" {
		t.Errorf("unexpected local mounts: %v", v.LocalMounts)
	}
	if v.CUDA || !got["opencode"].CUDA {
		t.Errorf("cuda should be off unless set: claude=%v opencode=%v", v.CUDA, got["opencode"].CUDA)
	}
	if v.Audio || !got["opencode"].Audio {
		t.Errorf("audio should be off unless set: claude=%v opencode=%v", v.Audio, got["opencode"].Audio)
	}
}

func TestLoadVariantsMalformed(t *testing.T) {
	if _, err := loadVariants(writeVariants(t, "{not json")); err == nil {
		t.Fatal("expected an error for malformed json")
	}
}

func TestLoadVariantsEmptyCLIName(t *testing.T) {
	if _, err := loadVariants(writeVariants(t, `{"variants": {"": {"build_file": "Dockerfile"}}}`)); err == nil {
		t.Fatal("expected an error for a variant with an empty CLI name")
	}
}

func TestImageRepository(t *testing.T) {
	cases := map[string]string{
		"ghcr.io/you/claude:main":    "ghcr.io/you/claude",
		"ghcr.io/you/claude":         "ghcr.io/you/claude",
		"localhost:5000/claude":      "localhost:5000/claude",
		"localhost:5000/claude:main": "localhost:5000/claude",
		"claude@sha256:abc123":       "claude",
		"ghcr.io/You/Claude:Main":    "ghcr.io/you/claude",
	}
	for image, want := range cases {
		if got := imageRepository(image); got != want {
			t.Errorf("imageRepository(%q) = %q, want %q", image, got, want)
		}
	}
}

func TestVariantImageReplacesTag(t *testing.T) {
	got := variantImage("ghcr.io/you/claude:main", t.TempDir())
	repo, tag, ok := strings.Cut(got, ":")
	if !ok || repo != "ghcr.io/you/claude" {
		t.Fatalf("expected the base tag to be replaced, got %q", got)
	}
	digest, hasPrefix := strings.CutPrefix(tag, variantTagPrefix)
	if !hasPrefix {
		t.Errorf("tag %q is missing the %q prefix", tag, variantTagPrefix)
	}
	if len(digest) != variantTagLen {
		t.Errorf("digest %q has length %d, want %d", digest, len(digest), variantTagLen)
	}
}

// The tag must not change with how the directory was spelled, or an unchanged
// project would look unbuilt and rebuild on every run.
func TestVariantImageStablePerDirectory(t *testing.T) {
	dir := t.TempDir()
	want := variantImage("claude", dir)
	for _, spelling := range []string{dir + "/", dir + "/.", filepath.Join(dir, "sub", "..")} {
		if got := variantImage("claude", spelling); got != want {
			t.Errorf("variantImage(_, %q) = %q, want %q", spelling, got, want)
		}
	}
	if variantImage("claude", t.TempDir()) == want {
		t.Error("expected different projects to get different tags")
	}
}

func TestLoadVariantsDuplicateOf(t *testing.T) {
	content := `{"variants": [{"of": "claude"}, {"of": "claude", "build_file": "Other"}]}`
	if _, err := loadVariants(writeVariants(t, content)); err == nil {
		t.Fatal("expected an error for two variants of the same CLI")
	}
}

func TestWriteFileIfMissingKeepsExisting(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".dp", "README.md")

	created, err := writeFileIfMissing(p, "first")
	if err != nil || !created {
		t.Fatalf("expected the file to be created, got created=%v err=%v", created, err)
	}
	created, err = writeFileIfMissing(p, "second")
	if err != nil || created {
		t.Fatalf("expected the existing file to be kept, got created=%v err=%v", created, err)
	}
	if got, _ := os.ReadFile(p); string(got) != "first" {
		t.Fatalf("expected the original content, got %q", got)
	}
}

func TestDescribeOSRelease(t *testing.T) {
	cases := map[string]struct {
		content string
		want    string
	}{
		"fedora": {
			content: "NAME=\"Fedora Linux\"\nID=fedora\nPRETTY_NAME=\"Fedora Linux 42 (Container Image)\"\n",
			want:    "Fedora Linux 42 (Container Image) (install packages with dnf)",
		},
		"debian": {
			content: "PRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\nNAME=\"Debian GNU/Linux\"\nID=debian\n",
			want:    "Debian GNU/Linux 12 (bookworm) (install packages with apt-get)",
		},
		"id like": {
			content: "NAME='Rocky Linux'\nID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\n",
			want:    "Rocky Linux (install packages with dnf)",
		},
		"unknown distro": {
			content: "NAME=Wolfi\nID=wolfi\n",
			want:    "Wolfi",
		},
		"no name": {
			content: "# nothing useful\nID=debian\n",
			want:    "",
		},
	}
	for name, c := range cases {
		if got := describeOSRelease(c.content); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// A project's "audio" comes with the repo, so it needs the user's yes, once.
func TestConfirmVariantAudio(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	testStore, err := db.NewStore()
	if err != nil {
		t.Fatal(err)
	}
	prev := store
	store = testStore
	t.Cleanup(func() { store = prev; testStore.Close() })
	for name, flags := range map[string][2]bool{"app": {true, false}, "player": {true, true}, "headless": {false, false}} {
		if err := store.AddCLI(name, "img", flags[0], flags[1]); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	ask := func(of string, audio bool, stdin string) (bool, error) {
		withStdin(t, stdin)
		return confirmVariantAudio(container.RuntimePodman, models.Variant{Of: of, Audio: audio}, dir)
	}

	// These have nothing to ask, so the empty stdin must not matter.
	for _, c := range []struct {
		of    string
		audio bool
	}{{"app", false}, {"player", true}, {"headless", true}} {
		if ok, err := ask(c.of, c.audio, ""); ok || err != nil {
			t.Errorf("%s: got %v, %v; want no grant and no prompt", c.of, ok, err)
		}
	}

	if ok, err := ask("app", true, "n\n"); ok || err != nil {
		t.Errorf("declined: got %v, %v", ok, err)
	}
	if _, err := ask("app", true, ""); err == nil {
		t.Error("expected an error when nothing answers the prompt")
	}
	if ok, err := ask("app", true, "y\n"); !ok || err != nil {
		t.Errorf("accepted: got %v, %v", ok, err)
	}

	// Once recorded it isn't asked again.
	if err := store.RecordVariantBuild("app", projectKey(dir), "img:v", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.SetVariantAudio("app", projectKey(dir), true); err != nil {
		t.Fatal(err)
	}
	if ok, err := ask("app", true, ""); !ok || err != nil {
		t.Errorf("already accepted: got %v, %v", ok, err)
	}
}
