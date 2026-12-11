package db

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/config"
)

func TestSchemaDumpResolvesPasswordAndCleartextEnv(t *testing.T) {
	t.Run("postgres", func(t *testing.T) {
		var got config.PasswordRequest
		conn := &DB{database: &database{
			dialect: Postgres,
			url:     "postgres://app@db.internal:5433/orders",
			password: func(_ context.Context, req config.PasswordRequest) (string, error) {
				got = req
				return "fresh-pg-token", nil
			},
		}}

		_, env, err := conn.postgresArguments(t.Context())
		if err != nil {
			t.Fatalf("postgresArguments failed: %v", err)
		}
		want := config.PasswordRequest{Host: "db.internal", Port: 5433, Username: "app"}
		if got != want {
			t.Errorf("provider received %+v, want %+v", got, want)
		}
		if !slices.Contains(env, "PGPASSWORD=fresh-pg-token") {
			t.Errorf("env = %v, want PGPASSWORD=fresh-pg-token", env)
		}
	})

	t.Run("postgres error wraps ErrPassword", func(t *testing.T) {
		boom := errors.New("iam failed")
		conn := &DB{database: &database{
			dialect: Postgres,
			url:     "postgres://app@db.internal/orders",
			password: func(context.Context, config.PasswordRequest) (string, error) {
				return "", boom
			},
		}}

		_, _, err := conn.postgresArguments(t.Context())
		if !errors.Is(err, ErrPassword) || !errors.Is(err, boom) {
			t.Fatalf("postgresArguments error = %v, want ErrPassword wrapping %v", err, boom)
		}
	})

	t.Run("mysql with cleartext enabled", func(t *testing.T) {
		var got config.PasswordRequest
		conn := &DB{database: &database{
			dialect: MySQL,
			url:     "mysql://app@db.internal:3307/orders?tls=true&allowCleartextPasswords=true",
			password: func(_ context.Context, req config.PasswordRequest) (string, error) {
				got = req
				return "fresh-mysql-token", nil
			},
		}}

		path, database, env, err := conn.mysqlOptions(t.Context())
		if err != nil {
			t.Fatalf("mysqlOptions failed: %v", err)
		}
		defer os.Remove(path)

		want := config.PasswordRequest{Host: "db.internal", Port: 3307, Username: "app"}
		if got != want {
			t.Errorf("provider received %+v, want %+v", got, want)
		}
		if database != "orders" {
			t.Errorf("database = %q, want orders", database)
		}
		if !slices.Contains(env, "LIBMYSQL_ENABLE_CLEARTEXT_PLUGIN=1") {
			t.Errorf("env = %v, want LIBMYSQL_ENABLE_CLEARTEXT_PLUGIN=1", env)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), `password="fresh-mysql-token"`) {
			t.Errorf("option file missing resolved password:\n%s", content)
		}
	})

	t.Run("mysql without cleartext omits env", func(t *testing.T) {
		conn := &DB{database: &database{
			dialect: MySQL,
			url:     "mysql://app@db.internal/orders?tls=true",
			password: func(context.Context, config.PasswordRequest) (string, error) {
				return "secret", nil
			},
		}}

		path, _, env, err := conn.mysqlOptions(t.Context())
		if err != nil {
			t.Fatalf("mysqlOptions failed: %v", err)
		}
		defer os.Remove(path)

		if len(env) != 0 {
			t.Errorf("env = %v, want empty when allowCleartextPasswords is not set", env)
		}
	})

	t.Run("mysql error wraps ErrPassword", func(t *testing.T) {
		boom := errors.New("iam failed")
		conn := &DB{database: &database{
			dialect: MySQL,
			url:     "mysql://app@db.internal/orders",
			password: func(context.Context, config.PasswordRequest) (string, error) {
				return "", boom
			},
		}}

		_, _, _, err := conn.mysqlOptions(t.Context())
		if !errors.Is(err, ErrPassword) || !errors.Is(err, boom) {
			t.Fatalf("mysqlOptions error = %v, want ErrPassword wrapping %v", err, boom)
		}
	})
}
