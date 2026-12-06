package scriptgen

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/urestic/urestic/backend/internal/repositories"
)

// Static checks: every script type is free of Python wrappers, package-manager
// auto-install and unreplaced placeholders, and wires the new events.
func TestGeneratedScriptsAreSelfContained(t *testing.T) {
	repository := repositories.Repository{Name: "Main", Backend: "b2", RepoURL: "b2:bucket:path"}
	request := Request{
		SecretMode: "inline", SourceDirs: []string{"/data/it's here"}, Tags: []string{"daily"},
		Retention: Retention{KeepLast: 3, Prune: true}, Options: BackupOptions{RunCheck: true, CheckReadDataSubset: "5%"},
		Notify: NotifySettings{Enabled: true, Channels: []NotifyChannel{
			{Name: "tg", Type: "telegram", Settings: map[string]string{"bot_token": "********", "chat_id": "42"}},
			{Name: "mail", Type: "email", Settings: map[string]string{"host": "smtp.example.com", "port": "587", "username": "u", "password": "p'w", "to": "a@example.com"}},
			{Name: "hook", Type: "webhook", Settings: map[string]string{"url": "https://hook.example.com/x"}},
		}},
		ResticPassword: "pw'x",
	}
	for _, scriptType := range []string{"python", "js", "sh", "ps1"} {
		request.ScriptType = scriptType
		files := Generate(repository, request).Files
		if len(files) != 2 || !strings.HasSuffix(files[1].Name, "-config.json") {
			t.Fatalf("%s: unexpected files %v", scriptType, files)
		}
		script := files[0].Content
		for _, forbidden := range []string{"apt-get", "dnf install", "winget", "choco ", "brew install"} {
			if strings.Contains(script, forbidden) {
				t.Errorf("%s script contains %q", scriptType, forbidden)
			}
		}
		if placeholder := regexp.MustCompile(`__[A-Z_]+__`).FindString(script); placeholder != "" {
			t.Errorf("%s script has unreplaced placeholder %s", scriptType, placeholder)
		}
		if scriptType != "python" && strings.Contains(strings.ToLower(script), "python") {
			t.Errorf("%s script still depends on Python", scriptType)
		}
		for _, event := range []string{"backup_failed", "forget_prune_failed", "forget_prune_success", "check_failed", "unlock_performed", "backup_success"} {
			if !strings.Contains(script, event) {
				t.Errorf("%s script never emits %s", scriptType, event)
			}
		}
	}
	sh := Generate(repository, Request{ScriptType: "sh", SecretMode: "inline", SourceDirs: []string{"/data/it's here"}, Tags: []string{"daily"},
		Retention: Retention{KeepLast: 3}, Options: BackupOptions{RunCheck: true, CheckReadDataSubset: "5%"},
		Notify: request.Notify, ResticPassword: "pw'x"}).Files[0].Content
	for _, want := range []string{
		`send_telegram '<填写 bot_token>' '42'`,
		`send_email 'smtp.example.com' '587' 'u' 'p'\''w' 'u' 'a@example.com'`,
		`restic backup '/data/it'\''s here' --tag 'daily' --json`,
		`restic forget --tag 'daily' --keep-last 3`,
		`restic check --read-data-subset '5%'`,
	} {
		if !strings.Contains(sh, want) {
			t.Fatalf("sh script missing %q:\n%s", want, sh)
		}
	}
	ps1 := Generate(repository, Request{ScriptType: "ps1", SourceDirs: []string{`D:\data`}}).Files[0].Content
	if !strings.HasPrefix(ps1, utf8BOM) || !strings.Contains(ps1, "$LASTEXITCODE") {
		t.Fatal("ps1 must start with a UTF-8 BOM and check native exit codes")
	}
	if strings.Contains(Generate(repository, Request{ScriptType: "sh", SourceDirs: []string{"/d"}}).Files[0].Content, "restic forget") {
		t.Fatal("forget must be skipped when no retention policy is set")
	}
}

type scriptRunner struct {
	name    string
	command func(path string) []string
	ext     string
	ok      func() bool
}

func runners() []scriptRunner {
	has := func(name string) func() bool {
		return func() bool { _, err := exec.LookPath(name); return err == nil }
	}
	return []scriptRunner{
		{"sh", func(p string) []string { return []string{"bash", p} }, "sh", has("bash")},
		{"python", func(p string) []string { return []string{pythonBinary(), p} }, "py", func() bool { return pythonBinary() != "" }},
		{"js", func(p string) []string { return []string{"node", p} }, "js", has("node")},
		{"ps1", func(p string) []string {
			return []string{powershellBinary(), "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", p}
		}, "ps1", func() bool { return powershellBinary() != "" }},
	}
}

func pythonBinary() string {
	for _, name := range []string{"python3", "python"} {
		if path, err := exec.LookPath(name); err == nil {
			if out, err := exec.Command(path, "-c", "import sys;print(sys.version_info[0])").Output(); err == nil && strings.TrimSpace(string(out)) == "3" {
				return path
			}
		}
	}
	return ""
}

func powershellBinary() string {
	for _, name := range []string{"pwsh", "powershell"} {
		if path, err := exec.LookPath(name); err == nil {
			if exec.Command(path, "-NoProfile", "-Command", "exit 0").Run() == nil {
				return path
			}
		}
	}
	return ""
}

// End-to-end: each script type runs for real against a disposable local
// repository, with local HTTP endpoints for Telegram/Webhook and a fake
// STARTTLS SMTP server. Set URESTIC_TEST_RESTIC to enable.
func TestGeneratedScriptsRunWithRealRestic(t *testing.T) {
	restic := os.Getenv("URESTIC_TEST_RESTIC")
	if restic == "" {
		t.Skip("set URESTIC_TEST_RESTIC to a restic binary")
	}
	for _, runner := range runners() {
		runner := runner
		t.Run(runner.name, func(t *testing.T) {
			if !runner.ok() {
				t.Skipf("%s interpreter not available", runner.name)
			}
			runScriptScenario(t, runner, restic)
		})
	}
}

type hookLog struct {
	mu       sync.Mutex
	messages []map[string]any
	auth     []string
	paths    []string
}

func (h *hookLog) snapshot() ([]map[string]any, []string, []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]map[string]any(nil), h.messages...), append([]string(nil), h.auth...), append([]string(nil), h.paths...)
}

func (h *hookLog) events() []string {
	messages, _, paths := h.snapshot()
	events := []string{}
	for index, message := range messages {
		if paths[index] == "/hook" {
			events = append(events, message["event"].(string))
		}
	}
	return events
}

func runScriptScenario(t *testing.T, runner scriptRunner, restic string) {
	hooks := &hookLog{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Errorf("invalid JSON to %s: %v %s", r.URL.Path, err, body)
		}
		hooks.mu.Lock()
		hooks.messages = append(hooks.messages, payload)
		hooks.auth = append(hooks.auth, r.Header.Get("Authorization"))
		hooks.paths = append(hooks.paths, r.URL.Path)
		hooks.mu.Unlock()
	}))
	defer server.Close()
	smtp := startFakeSMTP(t)
	// Windows Schannel curl and .NET SmtpClient only trust the system store,
	// so the TLS mail path is asserted where custom CAs can be injected.
	mailTestable := runner.name == "python" || runner.name == "js" || (runner.name == "sh" && runtime.GOOS != "windows")

	dir := t.TempDir()
	source := filepath.Join(dir, "src")
	os.MkdirAll(source, 0o755)
	os.WriteFile(filepath.Join(source, "a.txt"), []byte(strings.Repeat("urestic\n", 1000)), 0o644)
	repoPath := filepath.ToSlash(filepath.Join(dir, "repo"))
	channels := []NotifyChannel{
		{Name: "tg", Type: "telegram", Settings: map[string]string{"bot_token": "TOKEN", "chat_id": "42"}},
		{Name: "hook", Type: "webhook", Settings: map[string]string{"url": server.URL + "/hook", "token": "hook-secret"}},
	}
	if mailTestable {
		channels = append(channels, NotifyChannel{Name: "mail", Type: "email", Settings: map[string]string{
			"host": "localhost", "port": smtp.port, "username": "mailer", "password": "mail-secret", "from": "urestic@example.com", "to": "ops@example.com, oncall@example.com",
		}})
	}
	request := Request{
		ScriptType: runner.name, SecretMode: "inline", ResticPassword: "pw'x",
		SourceDirs: []string{filepath.ToSlash(source)}, Tags: []string{"daily", "web 1"},
		Retention: Retention{KeepLast: 2, Prune: true},
		Options:   BackupOptions{InitIfMissing: true, Host: "fixture-host", RunCheck: true},
		Notify:    NotifySettings{Enabled: true, Channels: channels},
	}
	normalized, err := Normalize(request)
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(),
		"URESTIC_TELEGRAM_API="+server.URL+"/tg",
		"CURL_CA_BUNDLE="+smtp.caFile, "SSL_CERT_FILE="+smtp.caFile, "NODE_EXTRA_CA_CERTS="+smtp.caFile,
		"PYTHONIOENCODING=utf-8",
		"PATH="+filepath.Dir(restic)+string(os.PathListSeparator)+os.Getenv("PATH"))
	run := func(req Request) (string, error) {
		files := Generate(repositories.Repository{Name: "it", Backend: "local", RepoURL: repoPath}, req).Files
		for _, file := range files {
			os.WriteFile(filepath.Join(dir, file.Name), []byte(file.Content), 0o700)
		}
		args := runner.command(filepath.Join(dir, files[0].Name))
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Env = env
		done := make(chan struct{})
		var out []byte
		var runErr error
		go func() { out, runErr = cmd.CombinedOutput(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Minute):
			cmd.Process.Kill()
			t.Fatal("script timed out")
		}
		return string(out), runErr
	}

	// 1. Success: init, backup, forget --prune, check, success notification.
	out, err := run(normalized)
	if err != nil {
		t.Fatalf("backup failed: %v\n%s", err, out)
	}
	if strings.Contains(out, "通知发送失败") {
		t.Fatalf("a channel failed:\n%s", out)
	}
	events := hooks.events()
	if strings.Join(events, ",") != "forget_prune_success,backup_success" {
		t.Fatalf("unexpected webhook events %v\n%s", events, out)
	}
	messages, auth, paths := hooks.snapshot()
	var telegram string
	for index, path := range paths {
		if path == "/tg/botTOKEN/sendMessage" {
			telegram, _ = messages[index]["text"].(string)
		}
		if path == "/hook" && auth[index] != "Bearer hook-secret" {
			t.Fatalf("webhook auth header %q", auth[index])
		}
	}
	for _, want := range []string{"✅ Urestic 备份成功", "主机: fixture-host", "标签: daily, web 1", "新增数据:", "快照: "} {
		if !strings.Contains(telegram, want) {
			t.Fatalf("telegram text missing %q:\n%s\n--- output ---\n%s", want, telegram, out)
		}
	}
	for _, message := range messages {
		raw, _ := json.Marshal(message)
		if strings.Contains(string(raw), "pw'x") || strings.Contains(string(raw), "hook-secret") || strings.Contains(string(raw), "mail-secret") {
			t.Fatal("notification leaked a secret")
		}
	}
	if mailTestable {
		mails := smtp.waitFor(t, 2)
		_, auths := smtp.sessions()
		transcript := strings.Join(mails, "\n")
		// SMTP verbs are case-insensitive (Python's smtplib sends "mail FROM:").
		for _, want := range []string{"starttls", "mail from:<urestic@example.com>", "rcpt to:<ops@example.com>", "rcpt to:<oncall@example.com>", "subject: =?utf-8?b?"} {
			if !strings.Contains(strings.ToLower(transcript), want) {
				t.Fatalf("smtp transcript missing %q:\n%s", want, strings.Join(mails, "\n---\n"))
			}
		}
		if !strings.Contains(transcript, "fixture-host") {
			t.Fatalf("smtp body missing host:\n%s", transcript)
		}
		if auths[0] != "\x00mailer\x00mail-secret" {
			t.Fatalf("smtp auth %q", auths[0])
		}
	}

	// 2. Stale lock: a leftover lock file triggers unlock_performed.
	lockDir := filepath.Join(dir, "repo", "locks")
	staleLock(t, restic, repoPath, lockDir)
	if out, err := run(normalized); err != nil {
		t.Fatalf("backup with stale lock failed: %v\n%s", err, out)
	}
	if events := hooks.events(); !contains(events, "unlock_performed") {
		t.Fatalf("missing unlock_performed: %v", events)
	}

	// 3. Failure: missing source → non-zero exit and backup_failed.
	failing := normalized
	failing.SourceDirs = []string{filepath.ToSlash(filepath.Join(dir, "missing"))}
	before := len(hooks.events())
	out, err = run(failing)
	if err == nil {
		t.Fatalf("expected failure, got success:\n%s", out)
	}
	events = hooks.events()[before:]
	if len(events) != 1 || events[0] != "backup_failed" {
		t.Fatalf("expected only backup_failed, got %v\n%s", events, out)
	}
	messages, _, _ = hooks.snapshot()
	if details, _ := messages[len(messages)-1]["details"].(string); !strings.Contains(details, "错误:") {
		t.Fatalf("backup_failed lacks error summary: %q", details)
	}
}

// staleLock leaves a real lock behind by killing a stdin backup mid-run.
func staleLock(t *testing.T, restic, repo, lockDir string) {
	cmd := exec.Command(restic, "-r", repo, "backup", "--stdin", "--stdin-filename", "x")
	cmd.Env = append(os.Environ(), "RESTIC_PASSWORD=pw'x")
	stdin, _ := cmd.StdinPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stdin.Write([]byte("partial"))
	for i := 0; i < 50; i++ {
		if entries, _ := os.ReadDir(lockDir); len(entries) > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	cmd.Process.Kill()
	cmd.Wait()
	if entries, _ := os.ReadDir(lockDir); len(entries) == 0 {
		t.Fatal("could not create a stale lock")
	}
}

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
