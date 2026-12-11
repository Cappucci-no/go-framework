package mysql_test

import (
	"crypto/tls"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
)

func TestAnIPv6HostWithoutAPortDialsTheDefaultPort(t *testing.T) {
	conn, err := db.Open(db.Config{URL: "mysql://root@[::1]/app?timeout=1s"}, mysql.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	// A server needn't listen there: a failed dial names the address.
	if _, err := conn.Exec(t.Context(), "select 1"); err != nil && strings.Contains(err.Error(), "::1:3306]") {
		t.Errorf("Exec failed with %v, want it to dial [::1]:3306", err)
	}
}

func TestTLSChecksTheCertificateAgainstTheURLsHost(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverName := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		_ = listener.Close() // a second dial fails rather than waits
		if err != nil {
			return
		}
		defer conn.Close()

		// Just enough of a MySQL handshake for the client to ask for TLS.
		handshake := "\x0a" + "8.4.0\x00" + "\x01\x00\x00\x00" + "abcdefgh\x00" + "\x00\x0a" +
			"\xff" + "\x02\x00" + "\x00\x00" + "\x15" + strings.Repeat("\x00", 10) + "ijklmnopqrst\x00"
		if _, err := conn.Write(append([]byte{byte(len(handshake)), 0, 0, 0}, handshake...)); err != nil {
			return
		}
		header := make([]byte, 4)
		if _, err := io.ReadFull(conn, header); err != nil {
			return
		}
		if _, err := io.CopyN(io.Discard, conn, int64(header[0])|int64(header[1])<<8|int64(header[2])<<16); err != nil {
			return
		}

		// The hello carries the name the client checks the certificate
		// against. Go leaves it empty for an IP address.
		_ = tls.Server(conn, &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			serverName <- hello.ServerName
			return nil, errors.New("the test stops at the client's hello")
		}}).Handshake()
	}()

	_, port, _ := net.SplitHostPort(listener.Addr().String())
	conn, err := db.Open(db.Config{URL: "mysql://root@localhost:" + port + "/app?tls=true&timeout=5s"}, mysql.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_, _ = conn.Exec(t.Context(), "select 1")

	select {
	case name := <-serverName:
		if name != "localhost" {
			t.Errorf("the TLS hello named %q, want localhost", name)
		}
	default:
		t.Error("the client sent no TLS hello")
	}
}

func TestAllowCleartextPasswordsRequiresTLS(t *testing.T) {
	rejected := []string{
		"mysql://root@127.0.0.1/app?allowCleartextPasswords=true",
		"mysql://root@127.0.0.1/app?tls=false&allowCleartextPasswords=true",
		"mysql://root@127.0.0.1/app?tls=preferred&allowCleartextPasswords=true",
		"mysql://root@127.0.0.1/app?tls=true&allowFallbackToPlaintext=true&allowCleartextPasswords=true",
	}
	for _, rawURL := range rejected {
		conn, err := db.Open(db.Config{URL: rawURL}, mysql.Driver)
		if err == nil {
			_ = conn.Close()
			t.Errorf("Open(%q) succeeded, want an error requiring TLS", rawURL)
		}
	}

	accepted := []string{
		"mysql://root@127.0.0.1/app?tls=true&allowCleartextPasswords=true",
		"mysql://root@127.0.0.1/app?tls=skip-verify&allowCleartextPasswords=true",
	}
	for _, rawURL := range accepted {
		conn, err := db.Open(db.Config{URL: rawURL}, mysql.Driver)
		if err != nil {
			t.Errorf("Open(%q) failed: %v", rawURL, err)
			continue
		}
		_ = conn.Close()
	}
}
