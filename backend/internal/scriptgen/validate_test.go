package scriptgen

import "testing"

func TestNormalizeCron(t *testing.T) {
	valid := map[string]string{
		"":                  "0 2 * * *",
		"  0  2 * * * ":     "0 2 * * *",
		"*/15 * * * *":      "*/15 * * * *",
		"30 3 1-15/2 * 1-5": "30 3 1-15/2 * 1-5",
		"0 4 * jan-mar sun": "0 4 * jan-mar sun",
		"0 0 * * 7":         "0 0 * * 7",
		"@Daily":            "@daily",
		"5,35 1,13 * * *":   "5,35 1,13 * * *",
	}
	for input, want := range valid {
		got, err := NormalizeCron(input)
		if err != nil || got != want {
			t.Errorf("NormalizeCron(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{"0 2 * *", "0 2 * * * *", "60 * * * *", "0 24 * * *", "0 0 0 * *", "0 0 * 13 *", "0 0 * * 8",
		"*/0 * * * *", "5-1 * * * *", "a * * * *", "0 2 * * *; rm -rf /", "@reboot", "1,,2 * * * *", "0 0 * foo *"} {
		if _, err := NormalizeCron(input); err == nil {
			t.Errorf("NormalizeCron(%q) accepted an invalid expression", input)
		}
	}
}

func TestNormalizeRejectsUnsafeFields(t *testing.T) {
	base := func() Request {
		return Request{ScriptType: "python", SourceDirs: []string{"/data"}}
	}
	cases := map[string]func(*Request){
		"tag newline":      func(r *Request) { r.Tags = []string{"a\nb"} },
		"tag comma":        func(r *Request) { r.Tags = []string{"a,b"} },
		"keepWithin":       func(r *Request) { r.Retention.KeepWithin = "30 days" },
		"keepWithin unit":  func(r *Request) { r.Retention.KeepWithin = "30w" },
		"negative keep":    func(r *Request) { r.Retention.KeepLast = -1 },
		"host dash":        func(r *Request) { r.Options.Host = "--help" },
		"host space":       func(r *Request) { r.Options.Host = "a b" },
		"larger than":      func(r *Request) { r.Options.ExcludeLargerThan = "2 GB" },
		"exclude control":  func(r *Request) { r.Options.ExcludePatterns = []string{"*.tmp\r"} },
		"tag trailing nl":  func(r *Request) { r.Tags = []string{"daily\n"} },
		"source trailing":  func(r *Request) { r.SourceDirs = []string{"/data\n"} },
		"cron":             func(r *Request) { r.ScriptType = "cron"; r.Cron = "0 2 * *" },
		"event":            func(r *Request) { r.Notify.Events = []string{"anything"} },
		"check subset":     func(r *Request) { r.Options.RunCheck = true; r.Options.CheckReadDataSubset = "five" },
		"restore snapshot": func(r *Request) { r.Mode = "restore"; r.Restore.SnapshotID = "latest;rm" },
		"restore target":   func(r *Request) { r.Mode = "restore"; r.Restore.TargetDir = "restore" },
	}
	for name, mutate := range cases {
		request := base()
		mutate(&request)
		if _, err := Normalize(request); err == nil {
			t.Errorf("%s: expected rejection", name)
		}
	}
}

func TestNormalizeCleansValidInput(t *testing.T) {
	request := Request{ScriptType: "cron", Cron: " 0  3 * * * ", SourceDirs: []string{"/data"}, Tags: []string{" daily ", "daily", "web-1"},
		Retention: Retention{KeepWithin: " 1y6m "}, Options: BackupOptions{Host: " srv ", ExcludeLargerThan: "500M", CheckReadDataSubset: "5%"},
		Notify: NotifySettings{Events: []string{"backup_failed", " check_failed "}}}
	got, err := Normalize(request)
	if err != nil {
		t.Fatal(err)
	}
	if got.Cron != "0 3 * * *" || len(got.Tags) != 2 || got.Retention.KeepWithin != "1y6m" || got.Options.Host != "srv" {
		t.Fatalf("unexpected normalization: %+v", got)
	}
	if got.Options.CheckReadDataSubset != "" {
		t.Fatal("check subset must be dropped when check is disabled")
	}
	if len(got.Notify.Events) != 2 || got.Notify.Events[1] != "check_failed" {
		t.Fatalf("events not cleaned: %v", got.Notify.Events)
	}
	python := Request{ScriptType: "python", Cron: "garbage", SourceDirs: []string{"/data"}}
	if got, err := Normalize(python); err != nil || got.Cron != "" {
		t.Fatalf("cron must be ignored for non-cron scripts: %q %v", got.Cron, err)
	}
}
