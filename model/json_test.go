package model_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
)

type Kit struct {
	ID        int64
	Slug      string
	Tags      db.JSON[[]string]
	Specs     db.JSON[map[string]string]
	Notes     *db.JSON[[]string]
	UpdatedAt *time.Time
}

func (Kit) TableName() string { return "modeltest_kits" }

func (k *Kit) Creating(context.Context) error {
	if len(k.Tags.V) == 0 {
		k.Tags.V = []string{"default"}
	}

	return nil
}

func TestWritesTakeThePlainValueOfAJSONColumn(t *testing.T) {
	eachWithListener(t, func(t *testing.T, conn *db.DB, capture func(func() error) ([]string, error)) {
		ctx := conn.Context(t.Context())
		if err := conn.Schema().DropIfExists(ctx, "modeltest_kits"); err != nil {
			t.Fatal(err)
		}
		err := conn.Schema().Create(ctx, "modeltest_kits", func(table *db.Blueprint) {
			table.ID()
			table.String("slug").Unique()
			table.JSON("tags")
			table.JSON("specs")
			table.JSON("notes").Nullable()
			table.Timestamp("updated_at").Nullable()
		})
		if err != nil {
			t.Fatal(err)
		}

		kit := Kit{
			Slug:  "alpine",
			Tags:  db.NewJSON([]string{"rope", "knot"}),
			Specs: db.NewJSON(map[string]string{"colour": "red"}),
			Notes: new(db.NewJSON([]string{"dry"})),
		}
		if err := model.Create(ctx, &kit); err != nil {
			t.Fatal(err)
		}

		// Plain values and pointers fill both required and nullable JSON columns.
		borrowedNotes := []string{"checked"}
		err = model.Update(ctx, &kit, db.Values{
			"tags":  []string{"chain"},
			"specs": map[string]string{"colour": "blue"},
			"notes": &borrowedNotes,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(kit.Tags.V, []string{"chain"}) ||
			!maps.Equal(kit.Specs.V, map[string]string{"colour": "blue"}) ||
			kit.Notes == nil || !slices.Equal(kit.Notes.V, []string{"checked"}) {
			t.Errorf("after Update, kit holds tags=%v specs=%v notes=%v", kit.Tags.V, kit.Specs.V, kit.Notes)
		}

		// Setting the same plain values skips the UPDATE.
		queries, err := capture(func() error {
			return model.Update(ctx, &kit, db.Values{
				"tags":  []string{"chain"},
				"notes": []string{"checked"},
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(queries) != 0 {
			t.Errorf("unchanged plain JSON values ran %v, want no queries", queries)
		}

		// Present and absent Sometimes values, including a typed nil pointer, work directly.
		err = model.Update(ctx, &kit, db.Values{
			"tags":  validation.Sometimes[[]string]{Value: []string{"belay"}, Present: true},
			"specs": validation.Sometimes[map[string]string]{Present: false},
			"notes": validation.Sometimes[*[]string]{Value: nil, Present: true},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(kit.Tags.V, []string{"belay"}) ||
			!maps.Equal(kit.Specs.V, map[string]string{"colour": "blue"}) ||
			kit.Notes != nil {
			t.Errorf("after Sometimes update, kit holds tags=%v specs=%v notes=%v", kit.Tags.V, kit.Specs.V, kit.Notes)
		}

		// Values already wrapped in db.JSON still work by value or by pointer.
		wrapped := db.NewJSON([]string{"anchor"})
		if err := model.Update(ctx, &kit, db.Values{"tags": &wrapped, "notes": wrapped}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(kit.Tags.V, []string{"anchor"}) || kit.Notes == nil || !slices.Equal(kit.Notes.V, []string{"anchor"}) {
			t.Errorf("after wrapped update, kit holds tags=%v notes=%v", kit.Tags.V, kit.Notes)
		}

		// Query updates accept plain values too.
		if _, err := model.Query[Kit]().WhereEq("id", kit.ID).Update(ctx, db.Values{"tags": []string{"queried"}, "notes": nil}); err != nil {
			t.Fatal(err)
		}
		fresh, err := model.Fresh(ctx, &kit)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(fresh.Tags.V, []string{"queried"}) || fresh.Notes != nil {
			t.Errorf("after query update, fresh holds tags=%v notes=%v", fresh.Tags.V, fresh.Notes)
		}

		// FirstOrCreate fills Creating hooks and inserts plain values into JSON columns.
		created, wasCreated, err := model.FirstOrCreate[Kit](ctx, db.Values{"slug": "coastal"}, db.Values{
			"tags":  []string{"kayak"},
			"specs": map[string]string{"hull": "kevlar"},
			"notes": []string{"packed"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !wasCreated ||
			!slices.Equal(created.Tags.V, []string{"kayak"}) ||
			!maps.Equal(created.Specs.V, map[string]string{"hull": "kevlar"}) ||
			created.Notes == nil || !slices.Equal(created.Notes.V, []string{"packed"}) {
			t.Errorf("FirstOrCreate returned created=%v tags=%v specs=%v notes=%v", wasCreated, created.Tags.V, created.Specs.V, created.Notes)
		}

		// UpdateOrCreate updates an existing row with plain JSON values.
		updated, wasCreated, err := model.UpdateOrCreate[Kit](ctx, db.Values{"slug": "coastal"}, db.Values{
			"tags": []string{"paddle"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if wasCreated || !slices.Equal(updated.Tags.V, []string{"paddle"}) {
			t.Errorf("UpdateOrCreate returned created=%v tags=%v", wasCreated, updated.Tags.V)
		}

		// Passing a mismatched type returns an error naming the column and leaves the row unchanged.
		err = model.Update(ctx, &fresh, db.Values{"tags": 42})
		if err == nil || !strings.Contains(err.Error(), "tags") {
			t.Errorf("Update with an int for tags = %v, want an error naming the column", err)
		}
		stillFresh, err := model.Fresh(ctx, &fresh)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(stillFresh.Tags.V, []string{"queried"}) {
			t.Errorf("failed update left tags=%v", stillFresh.Tags.V)
		}
	})
}
