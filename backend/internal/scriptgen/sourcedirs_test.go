package scriptgen

import (
	"reflect"
	"testing"
)

func TestNormalizeSourceDirsRejectsEmptyAndAbnormalPaths(t *testing.T) {
	invalid := map[string][]string{
		"nil":            nil,
		"blank":          {"", "  "},
		"relative":       {"data"},
		"dot relative":   {"./data"},
		"home tilde":     {"~/data"},
		"dotdot":         {"/var/../etc"},
		"dotdot windows": {`D:\data\..\x`},
		"newline":        {"/data\n/etc"},
		"control":        {"/da\x00ta"},
		"drive only":     {"D:"},
		"drive relative": {"D:data"},
		"double slash":   {"//server/share"},
		"device path":    {`\\?\C:\data`},
		"bad unc":        {`\\server`},
		"one bad":        {"/ok", "relative"},
	}
	for name, dirs := range invalid {
		if _, err := NormalizeSourceDirs(Request{Mode: "backup", SourceDirs: dirs}); err == nil {
			t.Errorf("%s: expected rejection for %q", name, dirs)
		}
	}
}

func TestNormalizeSourceDirsAcceptsAbsolutePaths(t *testing.T) {
	got, err := NormalizeSourceDirs(Request{SourceDirs: []string{" /var/www ", "/", `D:\data`, "c:/Users/x", `\\nas\share\dir`, "/var/www", "", "/srv/a..b"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/var/www", "/", `D:\data`, "c:/Users/x", `\\nas\share\dir`, "/srv/a..b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
	got, err = NormalizeSourceDirs(Request{Mode: "restore", SourceDirs: []string{"relative"}})
	if err != nil || len(got) != 0 {
		t.Fatalf("restore mode should ignore sources, got %q %v", got, err)
	}
}
