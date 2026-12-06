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
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSMTP is a STARTTLS SMTP server with a throwaway CA. Each completed
// session (QUIT) appends its transcript to mails.
type fakeSMTP struct {
	port   string
	caFile string
	mu     sync.Mutex
	mails  []string
	auths  []string
	signal chan struct{}
}

func (s *fakeSMTP) sessions() ([]string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.mails...), append([]string(nil), s.auths...)
}

// waitFor blocks until at least n sessions have completed.
func (s *fakeSMTP) waitFor(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.After(15 * time.Second)
	for {
		mails, _ := s.sessions()
		if len(mails) >= n {
			return mails
		}
		select {
		case <-s.signal:
		case <-deadline:
			t.Fatalf("expected %d mail sessions, got %d", n, len(mails))
		}
	}
}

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
	s := &fakeSMTP{port: port, caFile: filepath.ToSlash(caFile), signal: make(chan struct{}, 64)}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go s.serve(conn, tlsConfig)
		}
	}()
	return s
}

func (s *fakeSMTP) serve(conn net.Conn, tlsConfig *tls.Config) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	var log strings.Builder
	auth := ""
	var rw net.Conn = conn
	reader := bufio.NewReader(rw)
	write := func(line string) { io.WriteString(rw, line+"\r\n") }
	write("220 localhost ESMTP")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		log.WriteString(line + "\n")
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
				log.WriteString("tls error: " + err.Error() + "\n")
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
			auth = string(decoded)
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
				log.WriteString(strings.TrimRight(data, "\r\n") + "\n")
			}
			write("250 queued")
		case upper == "QUIT":
			write("221 bye")
			s.mu.Lock()
			s.mails = append(s.mails, log.String())
			s.auths = append(s.auths, auth)
			s.mu.Unlock()
			s.signal <- struct{}{}
			return
		default:
			write("250 ok")
		}
	}
}
