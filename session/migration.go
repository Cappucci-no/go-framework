package session

import (
	"cmp"
	"context"

	"go.laravel.com/config"
	"go.laravel.com/internal/scope"
	"go.laravel.com/schema"
)

// CreateTable creates the sessions table used by the database session driver.
// Register it directly in database/migrations/migrations.go:
//
//	{Name: "2026_01_01_000000_create_sessions_table", Run: session.CreateTable}
//
// The table name follows SESSION_TABLE when configured, defaulting to
// "sessions".
func CreateTable(ctx context.Context) error {
	tableName := "sessions"
	if app, ok := scope.Find[interface{ Config() *config.Config }](ctx); ok {
		tableName = cmp.Or(app.Config().Session.Table, tableName)
	}

	return schema.Create(ctx, tableName, func(table *schema.Blueprint) {
		table.String("id").Primary()
		table.ForeignID("user_id").Nullable().Index()
		table.String("ip_address").Length(45).Nullable()
		table.Text("user_agent").Nullable()
		table.LongText("payload")
		table.Timestamp("last_activity").Index()
	})
}
