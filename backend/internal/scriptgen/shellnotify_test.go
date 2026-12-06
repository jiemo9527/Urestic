package scriptgen

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/urestic/urestic/backend/internal/repositories"
)

func notifyRequest(channels []NotifyChannel) Request {
	return Request{
		ScriptType: "sh",
		SecretMode: "inline",
		SourceDirs: []string{"/data/it's here"},
		Tags:       []string{"daily"},
		Retention:  Retention{KeepLast: 3},
		Notify: NotifySettings{
			Enabled:  true,
			Events:   []string{"backup_success", "backup_failed"},
			Channels: channels,
		},
		ResticPassword: "pw'x",
	}
}

func TestShellNotifyScriptDoesNotNeedPython(t *testing.T) {
	repository := repositories.Repository{Name: "Main", Backend: "b2", RepoURL: "b2:bucket:path"}
	result := Generate(repository, notifyRequest([]NotifyChannel{
		{Name: "tg", Type: "telegram", Settings: map[string]string{"bot_token": "********", "chat_id": "42"}},
		{Name: "mail", Type: "email", Settings: map[string]string{"host": "smtp.example.com", "port": "465", "username": "u", "password": "p'w", "to": "a@example.com"}},
		{Name: "hook", Type: "webhook", Settings: map[string]string{"url": "https://hook.example.com/x"}},
	}))
	if len(result.Files) != 2 || result.Files[0].Name != "main-backup.sh" || result.Files[1].Name != "main-config.json" {
		t.Fatalf("unexpected files: %+v", result.Files)
	}
	script := result.Files[0].Content
	for _, forbidden := range []string{"python", ".py"} {
		if strings.Contains(strings.ToLower(script), forbidden) {
			t.Fatalf("sh notify script still references %q", forbidden)
		}
	}
	for _, want := range []string{
		`send_telegram '<填写 bot_token>' '42'`,
		`send_email 'smtp.example.com' '465' 'u' 'p'\''w' 'u' 'a@example.com'`,
		`send_webhook 'https://hook.example.com/x' ''`,
		`restic backup '/data/it'\''s here' --tag 'daily' --json`,
		`restic forget --tag 'daily' --keep-last 3`,
		`NOTIFY_EVENTS=('backup_success' 'backup_failed')`,
		"curl -fsS --max-time 20 -K - > /dev/null",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("script missing %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "__") {
		t.Fatal("unreplaced template placeholder")
	}
	if bash, err := exec.LookPath("bash"); err == nil {
		path := filepath.Join(t.TempDir(), "s.sh")
		os.WriteFile(path, []byte(script), 0o600)
		if out, err := exec.Command(bash, "-n", path).CombinedOutput(); err != nil {
			t.Fatalf("bash -n: %v %s", err, out)
		}
	}
}

// End-to-end: real bash + curl + restic against a disposable local repository,
// with local HTTP endpoints standing in for Telegram and the webhook.
func TestShellNotifyScriptRunsWithRealRestic(t *testing.T) {
	restic := os.Getenv("URESTIC_TEST_RESTIC")
	bash, bashErr := exec.LookPath("bash")
	_, curlErr := exec.LookPath("curl")
	if restic == "" || bashErr != nil || curlErr != nil {
		t.Skip("set URESTIC_TEST_RESTIC and provide bash + curl")
	}
	var mu sync.Mutex
	received := map[string][]map[string]any{}
	auth := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Errorf("invalid JSON to %s: %v %s", r.URL.Path, err, body)
		}
		mu.Lock()
		received[r.URL.Path] = append(received[r.URL.Path], payload)
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
	}))
	defer server.Close()
	smtp := startFakeSMTP(t)

	dir := t.TempDir()
	source := filepath.Join(dir, "src")
	os.MkdirAll(source, 0o755)
	os.WriteFile(filepath.Join(source, "a.txt"), []byte(strings.Repeat("urestic\n", 1000)), 0o644)
	repoPath := filepath.ToSlash(filepath.Join(dir, "repo"))
	channels := []NotifyChannel{
		{Name: "tg", Type: "telegram", Settings: map[string]string{"bot_token": "TOKEN", "chat_id": "42"}},
		{Name: "hook", Type: "webhook", Settings: map[string]string{"url": server.URL + "/hook", "token": "hook-secret"}},
	}
	request := notifyRequest(channels)
	request.SourceDirs = []string{filepath.ToSlash(source)}
	request.Tags = []string{`daily "quoted"`}
	request.Options.InitIfMissing = true
	request.Options.Host = "fixture-host"
	run := func(req Request) (string, error) {
		script := Generate(repositories.Repository{Name: "it", Backend: "local", RepoURL: repoPath}, req).Files[0].Content
		path := filepath.Join(dir, "backup.sh")
		os.WriteFile(path, []byte(script), 0o700)
		cmd := exec.Command(bash, path)
		cmd.Env = append(os.Environ(), "URESTIC_TELEGRAM_API="+server.URL+"/tg", "CURL_CA_BUNDLE="+smtp.caFile, "PATH="+filepath.Dir(restic)+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run(request); err != nil {
		t.Fatalf("backup script failed: %v\n%s", err, out)
	}
	mu.Lock()
	tg := received["/tg/botTOKEN/sendMessage"]
	hook := received["/hook"]
	mu.Unlock()
	if len(tg) != 1 || len(hook) != 1 {
		t.Fatalf("expected one telegram and one webhook message, got %v", received)
	}
	text, _ := tg[0]["text"].(string)
	for _, want := range []string{"✅ Urestic 备份成功", "主机: fixture-host", `标签: daily "quoted"`, "新增数据:", "快照: "} {
		if !strings.Contains(text, want) {
			t.Fatalf("telegram text missing %q:\n%s", want, text)
		}
	}
	if hook[0]["event"] != "backup_success" || auth[1] != "Bearer hook-secret" {
		t.Fatalf("unexpected webhook: %v auth=%q", hook[0], auth)
	}
	if strings.Contains(text, "pw'x") || strings.Contains(text, "hook-secret") {
		t.Fatal("notification leaked a secret")
	}

	// Failure path: missing source directory must exit non-zero and notify.
	// Schannel curl (Windows) ignores CURL_CA_BUNDLE, so the TLS mail check
	// only runs where curl uses OpenSSL-style CA files (Linux servers).
	curlVersion, _ := exec.Command("curl", "-V").Output()
	checkMail := !strings.Contains(string(curlVersion), "Schannel")
	if checkMail {
		request.Notify.Channels = append(request.Notify.Channels, NotifyChannel{Name: "mail", Type: "email", Settings: map[string]string{
			"host": "localhost", "port": smtp.port, "username": "mailer", "password": "mail-secret", "from": "urestic@example.com", "to": "ops@example.com, oncall@example.com",
		}})
	} else {
		t.Log("curl uses Schannel; skipping SMTP assertions")
	}
	request.SourceDirs = []string{filepath.ToSlash(filepath.Join(dir, "missing"))}
	if out, err := run(request); err == nil {
		t.Fatalf("expected failure, got success:\n%s", out)
	} else if strings.Contains(out, "通知发送失败") {
		t.Fatalf("a channel failed:\n%s", out)
	}
	mu.Lock()
	defer mu.Unlock()
	failed := received["/hook"]
	if len(failed) != 2 || failed[1]["event"] != "backup_failed" || !strings.Contains(failed[1]["details"].(string), "错误:") {
		t.Fatalf("missing backup_failed webhook: %v", failed)
	}
	if !checkMail {
		return
	}
	mail := smtp.wait(t)
	for _, want := range []string{"MAIL FROM:<urestic@example.com>", "RCPT TO:<ops@example.com>", "RCPT TO:<oncall@example.com>", "STARTTLS", "Subject: =?UTF-8?B?", "错误:", "主机: fixture-host"} {
		if !strings.Contains(mail, want) {
			t.Fatalf("smtp transcript missing %q:\n%s", want, mail)
		}
	}
	if !smtp.authOK() {
		t.Fatalf("smtp auth did not carry the configured credentials:\n%s", mail)
	}
}

type fakeSMTP struct {
	port   string
	caFile string
	mu     sync.Mutex
	log    strings.Builder
	auth   bool
	done   chan struct{}
}

func (s *fakeSMTP) authOK() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.auth }

func (s *fakeSMTP) wait(t *testing.T) string {
	select {
	case <-s.done:
	case <-time.After(10 * time.Second):
		t.Fatal("no mail received")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.log.String()
}

// startFakeSMTP serves one STARTTLS SMTP session with a throwaway CA.
func startFakeSMTP(t *testing.T) *fakeSMTP {
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTemplate := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "urestic test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, caCert, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0o600)
	tlsConfig := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	s := &fakeSMTP{port: port, caFile: filepath.ToSlash(caFile), done: make(chan struct{})}
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(20 * time.Second))
		var rw net.Conn = conn
		reader := bufio.NewReader(rw)
		write := func(line string) { io.WriteString(rw, line+"\r\n") }
		record := func(line string) { s.mu.Lock(); s.log.WriteString(line + "\n"); s.mu.Unlock() }
		write("220 localhost ESMTP")
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			record(line)
			upper := strings.ToUpper(line)
			switch {
			case strings.HasPrefix(upper, "EHLO"):
				if _, isTLS := rw.(*tls.Conn); isTLS {
					write("250-localhost")
					write("250 AUTH PLAIN LOGIN")
				} else {
					write("250-localhost")
					write("250 STARTTLS")
				}
			case upper == "STARTTLS":
				write("220 ready")
				tlsConn := tls.Server(conn, tlsConfig)
				if err := tlsConn.Handshake(); err != nil {
					record("tls error: " + err.Error())
					return
				}
				rw = tlsConn
				reader = bufio.NewReader(rw)
			case strings.HasPrefix(upper, "AUTH PLAIN"):
				encoded := strings.TrimSpace(line[len("AUTH PLAIN"):])
				if encoded == "" {
					write("334 ")
					next, _ := reader.ReadString('\n')
					encoded = strings.TrimSpace(next)
				}
				decoded, _ := base64.StdEncoding.DecodeString(encoded)
				s.mu.Lock()
				s.auth = string(decoded) == "\x00mailer\x00mail-secret"
				s.mu.Unlock()
				write("235 ok")
			case strings.HasPrefix(upper, "MAIL FROM"), strings.HasPrefix(upper, "RCPT TO"):
				write("250 ok")
			case upper == "DATA":
				write("354 go")
				for {
					data, err := reader.ReadString('\n')
					if err != nil {
						return
					}
					if data == ".\r\n" {
						break
					}
					record(strings.TrimRight(data, "\r\n"))
				}
				write("250 queued")
			case upper == "QUIT":
				write("221 bye")
				close(s.done)
				return
			default:
				write("250 ok")
			}
		}
	}()
	return s
}
