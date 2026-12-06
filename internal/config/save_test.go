package config

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"

	"spotplay/internal/testutil"
)

func TestSaveNewConfig(t *testing.T) {
	testutil.Home(t)
	t.Setenv("SPOTPLAY_WAIT", "true")
	s, err := loadArgs(t, "--transport=web")
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveClientID(s.Path, "prompted"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := toml.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved, map[string]any{"client-id": "prompted"}) {
		t.Fatalf("unexpected saved settings: %#v", saved)
	}
	if runtime.GOOS != "windows" {
		checkMode(t, s.Path, 0600)
		checkMode(t, filepath.Dir(s.Path), 0700)
	}
}

func checkMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s: got mode %o, want %o", path, got, want)
	}
}

func TestSavePrependsTOML(t *testing.T) {
	testutil.Home(t)
	const body = "# above the table\r\n[table]\r\n# below the table\r\nclient-id  =  'nested'"
	const id = "fixture with ' and \" quotes"
	for _, bom := range []string{"", utf8BOM} {
		path := filepath.Join(t.TempDir(), "settings.toml")
		writeFixture(t, path, bom+body)
		s, err := loadArgs(t, "--config", path)
		if err != nil || s.ClientID != "" {
			t.Fatalf("initial settings: %#v, %v", s, err)
		}
		if err := SaveClientID(s.Path, id); err != nil {
			t.Fatal(err)
		}
		entry, err := toml.Marshal(map[string]string{"client-id": id})
		if err != nil {
			t.Fatal(err)
		}
		checkFile(t, path, bom+string(entry)+body)
		s, err = loadArgs(t, "--config", path)
		if err != nil || s.ClientID != id {
			t.Fatalf("updated settings: %#v, %v", s, err)
		}
	}
}

func TestSaveReplacesExistingID(t *testing.T) {
	testutil.Home(t)
	for _, tc := range []struct {
		file, data string
		decode     func([]byte, any) error
	}{
		{"settings.toml", "CLIENT-ID = 'old'\n[extra]\nMixedCase = true\n", toml.Unmarshal},
		{"settings.yml", "client-id: old\nextra:\n  MixedCase: true\n", yaml.Unmarshal},
	} {
		t.Run(tc.file, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.file)
			writeFixture(t, path, tc.data)
			if runtime.GOOS != "windows" {
				if err := os.Chmod(path, 0640); err != nil {
					t.Fatal(err)
				}
			}
			if err := SaveClientID(path, "new"); err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" {
				checkMode(t, path, 0640)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := tc.decode(data, &got); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"client-id": "new", "extra": map[string]any{"MixedCase": true}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("updated settings: %#v, want %#v", got, want)
			}
		})
	}
}

func TestSaveLegacyYAML(t *testing.T) {
	testutil.Home(t)
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "spotplay", "config.yaml")
	writeFixture(t, path, "json: true\n")
	s, err := loadArgs(t)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveClientID(s.Path, "prompted"); err != nil {
		t.Fatal(err)
	}
	s, err = loadArgs(t)
	if err != nil || s.Path != path || !s.JSON || s.ClientID != "prompted" {
		t.Fatalf("legacy settings after save: %#v, %v", s, err)
	}
}

func TestSaveRejectsInvalidFilesWithoutChanges(t *testing.T) {
	testutil.Home(t)
	for _, tc := range []struct{ name, data string }{
		{"bad.toml", "client-id: private-fixture\n"},
		{"bad-utf8.toml", "# private-fixture\xff\n"},
		{"bad.yaml", "[private-fixture: \n"},
		{"multi.yml", "first: document\n---\nsecond: private-fixture\n"},
		{"list.yaml", "- private-fixture\n"},
		{"unknown.json", "{}"},
	} {
		path := filepath.Join(t.TempDir(), tc.name)
		writeFixture(t, path, tc.data)
		err := SaveClientID(path, "new")
		if err == nil || strings.Contains(err.Error(), "private-fixture") {
			t.Fatalf("%s: expected an error without settings values, got %v", tc.name, err)
		}
		checkFile(t, path, tc.data)
	}
}

func TestSaveRejectsNonRegularFiles(t *testing.T) {
	testutil.Home(t)
	dir := filepath.Join(t.TempDir(), "dir.toml")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := SaveClientID(dir, "new"); err == nil {
		t.Fatal("accepted directory")
	}
	path := filepath.Join(dir, "settings.toml")
	link := filepath.Join(dir, "link.toml")
	const original = "client-id = 'original'\n"
	writeFixture(t, path, original)
	if err := os.Symlink(path, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create test symlink: %v", err)
		}
		t.Fatal(err)
	}
	if err := SaveClientID(link, "new"); err == nil {
		t.Fatal("accepted symlink")
	}
	if target, err := os.Readlink(link); err != nil || target != path {
		t.Fatalf("changed symlink: %q, %v", target, err)
	}
	checkFile(t, path, original)
}
