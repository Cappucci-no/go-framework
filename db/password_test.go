package db_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
)

func TestSQLiteRejectsAPasswordProvider(t *testing.T) {
	conn, err := db.Open(db.Config{
		URL: "sqlite::memory:",
		Password: func(context.Context, config.PasswordRequest) (string, error) {
			return "secret", nil
		},
	}, sqlite.Driver)
	if err == nil {
		_ = conn.Close()
		t.Fatal("Open(sqlite::memory:) with a Password callback succeeded, want an error")
	}
}

func TestPasswordProviderErrorsWrapErrPasswordAndClassifyAsConnectionFailure(t *testing.T) {
	boom := errors.New("token service unavailable")

	cases := []struct {
		name     string
		url      string
		wantHost string
		wantPort int
		wantUser string
	}{
		{
			name:     "postgres explicit port",
			url:      "postgres://app@127.0.0.1:1/app",
			wantHost: "127.0.0.1",
			wantPort: 1,
			wantUser: "app",
		},
		{
			name:     "postgres default port",
			url:      "postgres://app@127.0.0.1/app",
			wantHost: "127.0.0.1",
			wantPort: 5432,
			wantUser: "app",
		},
		{
			name:     "mysql explicit port",
			url:      "mysql://app@127.0.0.1:1/app",
			wantHost: "127.0.0.1",
			wantPort: 1,
			wantUser: "app",
		},
		{
			name:     "mysql default port",
			url:      "mysql://app@127.0.0.1/app",
			wantHost: "127.0.0.1",
			wantPort: 3306,
			wantUser: "app",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			var got config.PasswordRequest
			conn, err := db.Open(db.Config{
				URL: tc.url,
				Password: func(_ context.Context, req config.PasswordRequest) (string, error) {
					calls.Add(1)
					got = req
					return "", boom
				},
			}, postgres.Driver, mysql.Driver)
			if err != nil {
				t.Fatalf("Open failed: %v", err)
			}
			t.Cleanup(func() { _ = conn.Close() })

			_, err = conn.Exec(t.Context(), "select 1")
			if err == nil {
				t.Fatal("Exec succeeded, want provider error")
			}
			if !errors.Is(err, db.ErrPassword) {
				t.Errorf("Exec error %v does not match db.ErrPassword", err)
			}
			if !errors.Is(err, boom) {
				t.Errorf("Exec error %v does not unwrap to provider error", err)
			}
			if failure := db.FailureOf(err); failure != db.ConnectionFailure {
				t.Errorf("FailureOf(err) = %v, want ConnectionFailure", failure)
			}
			if calls.Load() != 1 {
				t.Errorf("provider ran %d times, want 1", calls.Load())
			}
			want := config.PasswordRequest{Host: tc.wantHost, Port: tc.wantPort, Username: tc.wantUser}
			if got != want {
				t.Errorf("provider received %+v, want %+v", got, want)
			}
		})
	}
}

func TestPasswordProviderRespectsContextCancellation(t *testing.T) {
	for _, rawURL := range []string{
		"postgres://app@127.0.0.1:1/app",
		"mysql://app@127.0.0.1:1/app",
	} {
		t.Run(rawURL, func(t *testing.T) {
			started := make(chan struct{})
			conn, err := db.Open(db.Config{
				URL: rawURL,
				Password: func(ctx context.Context, _ config.PasswordRequest) (string, error) {
					close(started)
					<-ctx.Done()
					return "", ctx.Err()
				},
			}, postgres.Driver, mysql.Driver)
			if err != nil {
				t.Fatalf("Open failed: %v", err)
			}
			t.Cleanup(func() { _ = conn.Close() })

			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() {
				_, err := conn.Exec(ctx, "select 1")
				done <- err
			}()

			<-started
			cancel()

			select {
			case err := <-done:
				if !errors.Is(err, db.ErrPassword) {
					t.Errorf("Exec error %v does not match db.ErrPassword", err)
				}
				if !errors.Is(err, context.Canceled) {
					t.Errorf("Exec error %v does not unwrap to context.Canceled", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Exec did not stop after context cancellation")
			}
		})
	}
}

func TestPasswordProviderPassesEachReplicasHost(t *testing.T) {
	boom := errors.New("stop before dialing")

	cases := []struct {
		name        string
		url         string
		readHost    string
		wantPrimary config.PasswordRequest
		wantReplica config.PasswordRequest
	}{
		{
			name:        "postgres",
			url:         "postgres://writer@primary.internal:5433/app",
			readHost:    "replica.internal:5434",
			wantPrimary: config.PasswordRequest{Host: "primary.internal", Port: 5433, Username: "writer"},
			wantReplica: config.PasswordRequest{Host: "replica.internal", Port: 5434, Username: "writer"},
		},
		{
			name:        "mysql",
			url:         "mysql://writer@primary.internal:3307/app",
			readHost:    "replica.internal:3308",
			wantPrimary: config.PasswordRequest{Host: "primary.internal", Port: 3307, Username: "writer"},
			wantReplica: config.PasswordRequest{Host: "replica.internal", Port: 3308, Username: "writer"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var seen []config.PasswordRequest
			conn, err := db.Open(db.Config{
				URL:       tc.url,
				ReadHosts: []string{tc.readHost},
				Password: func(_ context.Context, req config.PasswordRequest) (string, error) {
					mu.Lock()
					seen = append(seen, req)
					mu.Unlock()
					return "", boom
				},
			}, postgres.Driver, mysql.Driver)
			if err != nil {
				t.Fatalf("Open failed: %v", err)
			}
			t.Cleanup(func() { _ = conn.Close() })

			_, _ = conn.Exec(t.Context(), "select 1")
			_, _ = db.Select[int](conn.Context(t.Context()), "select 1")

			mu.Lock()
			got := append([]config.PasswordRequest(nil), seen...)
			mu.Unlock()
			if len(got) != 2 {
				t.Fatalf("saw %d password requests (%+v), want 2", len(got), got)
			}
			if got[0] != tc.wantPrimary {
				t.Errorf("write request = %+v, want %+v", got[0], tc.wantPrimary)
			}
			if got[1] != tc.wantReplica {
				t.Errorf("read request = %+v, want %+v", got[1], tc.wantReplica)
			}
		})
	}
}

func TestPasswordProviderRotatesAcrossConnectionsOnPostgres(t *testing.T) {
	adminURL := os.Getenv("LARAVEL_TEST_POSTGRES_URL")
	if adminURL == "" {
		t.Skip("LARAVEL_TEST_POSTGRES_URL is not set")
	}

	admin, err := db.Open(db.Config{URL: adminURL}, postgres.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })

	role := fmt.Sprintf("pw_rot_%d", time.Now().UnixNano())
	if _, err := admin.Exec(t.Context(), fmt.Sprintf("create role %s with login password 'first_secret'", role)); err != nil {
		t.Fatalf("creating test role: %v", err)
	}
	if _, err := admin.Exec(t.Context(), fmt.Sprintf("create database %s owner %s", role, role)); err != nil {
		_, _ = admin.Exec(context.Background(), fmt.Sprintf("drop role if exists %s", role))
		t.Fatalf("creating test database: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), fmt.Sprintf("drop database if exists %s with (force)", role))
		_, _ = admin.Exec(context.Background(), fmt.Sprintf("drop role if exists %s", role))
	})

	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	wantHost := u.Hostname()
	wantPort := 5432
	if rawPort := u.Port(); rawPort != "" {
		wantPort, _ = strconv.Atoi(rawPort)
	}
	u.User = url.User(role)
	u.Path = "/" + role
	userURL := u.String()

	var mu sync.Mutex
	currentPassword := "first_secret"
	var calls int
	var gotReq config.PasswordRequest

	conn, err := db.Open(db.Config{
		URL:            userURL,
		MaxConnections: 4,
		Password: func(_ context.Context, req config.PasswordRequest) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			gotReq = req
			return currentPassword, nil
		},
	}, postgres.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	// Two sequential queries reuse the first idle connection without calling the provider again.
	for range 2 {
		n, err := db.SelectOne[int](conn.Context(t.Context()), "select 1")
		if err != nil || n != 1 {
			t.Fatalf("select 1 returned (%d, %v), want (1, nil)", n, err)
		}
	}
	mu.Lock()
	if calls != 1 {
		t.Errorf("provider ran %d times across sequential queries, want 1", calls)
	}
	wantReq := config.PasswordRequest{Host: wantHost, Port: wantPort, Username: role}
	if gotReq != wantReq {
		t.Errorf("provider received %+v, want %+v", gotReq, wantReq)
	}
	mu.Unlock()

	// Pin connection 1 in a transaction, rotate the password on the server, and
	// open connection 2 while the first transaction stays open.
	tx, err := conn.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	if _, err := admin.Exec(t.Context(), fmt.Sprintf("alter role %s with password 'second_secret'", role)); err != nil {
		t.Fatalf("rotating role password: %v", err)
	}
	mu.Lock()
	currentPassword = "second_secret"
	mu.Unlock()

	n, err := db.SelectOne[int](conn.Context(t.Context()), "select 2")
	if err != nil || n != 2 {
		t.Fatalf("query on second connection after password rotation returned (%d, %v), want (2, nil)", n, err)
	}
	mu.Lock()
	if calls != 2 {
		t.Errorf("provider ran %d times after opening second connection, want 2", calls)
	}
	mu.Unlock()

	// The existing connection pinned in tx keeps working after the password rotated.
	n, err = db.SelectOne[int](tx.Context(t.Context()), "select 3")
	if err != nil || n != 3 {
		t.Fatalf("query on pinned transaction returned (%d, %v), want (3, nil)", n, err)
	}

	// DumpSchema passes the provider's password to pg_dump.
	dumpPath := filepath.Join(t.TempDir(), "schema.sql")
	if err := conn.DumpSchema(t.Context(), dumpPath, true); err != nil {
		t.Fatalf("DumpSchema with password provider failed: %v", err)
	}
	if data, err := os.ReadFile(dumpPath); err != nil || len(data) == 0 {
		t.Fatalf("DumpSchema wrote empty or unreadable dump (%d bytes, %v)", len(data), err)
	}
}

func TestPasswordProviderRotatesAcrossConnectionsOnMySQL(t *testing.T) {
	adminURL := os.Getenv("LARAVEL_TEST_MYSQL_URL")
	if adminURL == "" {
		t.Skip("LARAVEL_TEST_MYSQL_URL is not set")
	}

	admin, err := db.Open(db.Config{URL: adminURL}, mysql.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })

	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	wantHost := u.Hostname()
	wantPort := 3306
	if rawPort := u.Port(); rawPort != "" {
		wantPort, _ = strconv.Atoi(rawPort)
	}

	user := fmt.Sprintf("pw_rot_%d", time.Now().UnixNano())
	if _, err := admin.Exec(t.Context(), fmt.Sprintf("create database `%s`", user)); err != nil {
		t.Fatalf("creating test database: %v", err)
	}
	if _, err := admin.Exec(t.Context(), fmt.Sprintf("create user '%s'@'%%' identified by 'first_secret'", user)); err != nil {
		_, _ = admin.Exec(context.Background(), fmt.Sprintf("drop database if exists `%s`", user))
		t.Fatalf("creating test user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), fmt.Sprintf("drop database if exists `%s`", user))
		_, _ = admin.Exec(context.Background(), fmt.Sprintf("drop user if exists '%s'@'%%'", user))
	})
	if _, err := admin.Exec(t.Context(), fmt.Sprintf("grant all privileges on `%s`.* to '%s'@'%%'", user, user)); err != nil {
		t.Fatalf("granting privileges: %v", err)
	}

	u.User = url.User(user)
	u.Path = "/" + user
	userURL := u.String()

	var mu sync.Mutex
	currentPassword := "first_secret"
	var calls int
	var gotReq config.PasswordRequest

	conn, err := db.Open(db.Config{
		URL:            userURL,
		MaxConnections: 4,
		Password: func(_ context.Context, req config.PasswordRequest) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			gotReq = req
			return currentPassword, nil
		},
	}, mysql.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	for range 2 {
		n, err := db.SelectOne[int](conn.Context(t.Context()), "select 1")
		if err != nil || n != 1 {
			t.Fatalf("select 1 returned (%d, %v), want (1, nil)", n, err)
		}
	}
	mu.Lock()
	if calls != 1 {
		t.Errorf("provider ran %d times across sequential queries, want 1", calls)
	}
	wantReq := config.PasswordRequest{Host: wantHost, Port: wantPort, Username: user}
	if gotReq != wantReq {
		t.Errorf("provider received %+v, want %+v", gotReq, wantReq)
	}
	mu.Unlock()

	tx, err := conn.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	if _, err := admin.Exec(t.Context(), fmt.Sprintf("alter user '%s'@'%%' identified by 'second_secret'", user)); err != nil {
		t.Fatalf("rotating user password: %v", err)
	}
	mu.Lock()
	currentPassword = "second_secret"
	mu.Unlock()

	n, err := db.SelectOne[int](conn.Context(t.Context()), "select 2")
	if err != nil || n != 2 {
		t.Fatalf("query on second connection after password rotation returned (%d, %v), want (2, nil)", n, err)
	}
	mu.Lock()
	if calls != 2 {
		t.Errorf("provider ran %d times after opening second connection, want 2", calls)
	}
	mu.Unlock()

	n, err = db.SelectOne[int](tx.Context(t.Context()), "select 3")
	if err != nil || n != 3 {
		t.Fatalf("query on pinned transaction returned (%d, %v), want (3, nil)", n, err)
	}

	// Unprepared opens a temporary multiStatements pool and must use the password provider too.
	if _, err := conn.Unprepared(t.Context(), "select 1; select 2"); err != nil {
		t.Fatalf("Unprepared with password provider failed: %v", err)
	}

	// DumpSchema passes the provider's password to mysqldump.
	dumpPath := filepath.Join(t.TempDir(), "schema.sql")
	if err := conn.DumpSchema(t.Context(), dumpPath, true); err != nil {
		t.Fatalf("DumpSchema with password provider failed: %v", err)
	}
	if data, err := os.ReadFile(dumpPath); err != nil || len(data) == 0 {
		t.Fatalf("DumpSchema wrote empty or unreadable dump (%d bytes, %v)", len(data), err)
	}
}
