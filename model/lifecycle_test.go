package model_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/event"
	"go.laravel.com/model"
)

func TestFreshReadsTheRowIntoANewModel(t *testing.T) {
	each(t, func(t *testing.T, conn *db.DB) {
		ctx := conn.Context(t.Context())
		hello := find(t, conn, "hello")
		if _, err := model.Query[Post]().Where("slug", "=", "hello").Update(ctx, db.Values{"title": "Changed"}); err != nil {
			t.Fatal(err)
		}

		fresh, err := model.Fresh(ctx, &hello)
		if err != nil || fresh.Title != "Changed" || hello.Title != "Hello" {
			t.Errorf("Fresh returned %q (%v) and left %q, want Changed and Hello", fresh.Title, err, hello.Title)
		}

		if err := model.Delete(ctx, &hello); err != nil {
			t.Fatal(err)
		}
		if _, err := model.Fresh(ctx, &hello); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("Fresh of a deleted post returned %v, want not found", err)
		}
	})
}

func TestRefreshReloadsTheRelationshipsTheModelHolds(t *testing.T) {
	each(t, func(t *testing.T, conn *db.DB) {
		b := related(t, conn)
		ctx := conn.Context(t.Context())

		taylor, err := model.Query[User]().With("articles").Find(ctx, b.taylor.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := model.Create(ctx, &Article{UserID: taylor.ID, AuthorEmail: taylor.Email, Title: "Third", Votes: 1}); err != nil {
			t.Fatal(err)
		}

		if err := model.Refresh(ctx, &taylor); err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff([]string{"Hello", "Second", "Third"}, names(taylor.Articles, articleTitle)); diff != "" {
			t.Errorf("Refresh's articles differ (-want +got):\n%s", diff)
		}
		// A relationship the model didn't hold stays unloaded.
		if taylor.Profile != nil {
			t.Errorf("Refresh loaded the profile, which the model didn't hold: %+v", taylor.Profile)
		}
	})
}

func TestFreshAndRefreshReadFromTheWriter(t *testing.T) {
	dir := t.TempDir()
	writerURL := "sqlite://" + filepath.Join(dir, "writer.sqlite")
	replicaURL := "sqlite://" + filepath.Join(dir, "replica.sqlite")

	writer, err := db.Open(db.Config{URL: writerURL}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close() })

	replica, err := db.Open(db.Config{URL: replicaURL}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = replica.Close() })

	schemas := []string{
		"create table modeltest_posts (id integer primary key autoincrement, title varchar(255) not null, slug varchar(255) not null unique, body text null, votes integer not null default 0, status varchar(20) not null default 'draft', published_at datetime null, created_at datetime null, updated_at datetime null)",
		"create table modeltest_users (id integer primary key autoincrement, name varchar(255) not null, email varchar(255) not null unique)",
		"create table modeltest_profiles (id integer primary key autoincrement, user_id integer not null, bio text not null)",
		"create table modeltest_articles (id integer primary key autoincrement, user_id integer not null, editor_id integer null, author_email varchar(255) not null default '', title varchar(255) not null, votes integer not null default 0)",
	}
	for _, conn := range []*db.DB{writer, replica} {
		for _, stmt := range schemas {
			if _, err := conn.Exec(t.Context(), stmt); err != nil {
				t.Fatal(err)
			}
		}
	}

	writerCtx := writer.Context(t.Context())
	replicaCtx := replica.Context(t.Context())

	for _, seed := range []struct {
		ctx     context.Context
		post    string
		user    string
		article string
	}{
		{writerCtx, "Primary", "Primary User", "Primary Article"},
		{replicaCtx, "Replica", "Replica User", "Replica Article"},
	} {
		if err := model.Create(seed.ctx, &Post{Title: seed.post, Slug: "item", Status: "published"}); err != nil {
			t.Fatal(err)
		}
		user := User{Name: seed.user, Email: "user@laravel.com"}
		if err := model.Create(seed.ctx, &user); err != nil {
			t.Fatal(err)
		}
		if err := model.Create(seed.ctx, &Article{UserID: user.ID, AuthorEmail: user.Email, Title: seed.article, Votes: 10}); err != nil {
			t.Fatal(err)
		}
	}
	if err := model.Create(writerCtx, &Article{UserID: 1, AuthorEmail: "user@laravel.com", Title: "Writer Only Article", Votes: 20}); err != nil {
		t.Fatal(err)
	}

	for _, mode := range []struct {
		name   string
		sticky config.Sticky
	}{
		{"sticky", config.StickyAfterWrites},
		{"never_sticky", config.NeverSticky},
	} {
		t.Run(mode.name, func(t *testing.T) {
			replicated, err := db.Open(db.Config{
				URL:       writerURL,
				ReadHosts: []string{replicaURL},
				Sticky:    mode.sticky,
			}, sqlite.Driver)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = replicated.Close() })

			ctx := db.TrackWrites(replicated.Context(t.Context()))

			post, err := model.Find[Post](ctx, 1)
			if err != nil || post.Title != "Replica" {
				t.Fatalf("plain Find returned %+v (%v), want replica row", post, err)
			}

			fresh, err := model.Fresh(ctx, &post)
			if err != nil || fresh.Title != "Primary" || post.Title != "Replica" {
				t.Fatalf("Fresh returned %q (%v) and left %q, want Primary and Replica", fresh.Title, err, post.Title)
			}
			// Fresh must not stick subsequent plain reads to the writer.
			if after, err := model.Find[Post](ctx, 1); err != nil || after.Title != "Replica" {
				t.Fatalf("plain Find after Fresh returned %q (%v), want Replica", after.Title, err)
			}

			post.Title = "Edited"
			if err := model.Refresh(ctx, &post); err != nil || post.Title != "Primary" {
				t.Fatalf("Refresh left title %q (%v), want Primary", post.Title, err)
			}
			if after, err := model.Find[Post](ctx, 1); err != nil || after.Title != "Replica" {
				t.Fatalf("plain Find after Refresh returned %q (%v), want Replica", after.Title, err)
			}

			user, err := model.Query[User]().With("articles").Find(ctx, 1)
			if err != nil || user.Name != "Replica User" {
				t.Fatalf("plain With Find returned %+v (%v), want Replica User", user, err)
			}
			if diff := cmp.Diff([]string{"Replica Article"}, names(user.Articles, articleTitle)); diff != "" {
				t.Fatalf("plain With articles differ (-want +got):\n%s", diff)
			}

			if err := model.Refresh(ctx, &user); err != nil {
				t.Fatalf("Refresh user: %v", err)
			}
			if user.Name != "Primary User" {
				t.Errorf("Refresh user name = %q, want Primary User", user.Name)
			}
			if diff := cmp.Diff([]string{"Primary Article", "Writer Only Article"}, names(user.Articles, articleTitle)); diff != "" {
				t.Errorf("Refresh articles differ (-want +got):\n%s", diff)
			}
			if user.Profile != nil {
				t.Errorf("Refresh loaded unloaded profile: %+v", user.Profile)
			}

			// db.Writer(ctx), On(conn.Writer()), and locking queries propagate to eager and aggregate loaders.
			for name, query := range map[string]func() (User, error){
				"db.Writer": func() (User, error) {
					return model.Query[User]().With("articles").WithCount("articles").Find(db.Writer(ctx), 1)
				},
				"On(Writer)": func() (User, error) {
					return model.Query[User]().On(replicated.Writer()).With("articles").WithCount("articles").Find(ctx, 1)
				},
				"LockForUpdate": func() (User, error) {
					return model.Query[User]().LockForUpdate().With("articles").WithCount("articles").Find(ctx, 1)
				},
				"SharedLock": func() (User, error) {
					return model.Query[User]().SharedLock().With("articles").WithCount("articles").Find(ctx, 1)
				},
				"SkipLocked": func() (User, error) {
					return model.Query[User]().SkipLocked().With("articles").WithCount("articles").Find(ctx, 1)
				},
				"NoWait": func() (User, error) {
					return model.Query[User]().NoWait().With("articles").WithCount("articles").Find(ctx, 1)
				},
			} {
				got, err := query()
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if got.Name != "Primary User" {
					t.Errorf("%s name = %q, want Primary User", name, got.Name)
				}
				if diff := cmp.Diff([]string{"Primary Article", "Writer Only Article"}, names(got.Articles, articleTitle)); diff != "" {
					t.Errorf("%s articles differ (-want +got):\n%s", name, diff)
				}
				if got.ArticlesCount != 2 {
					t.Errorf("%s ArticlesCount = %d, want 2", name, got.ArticlesCount)
				}
			}

			// Inside a transaction, Fresh and Refresh stay on the active transaction.
			rollback := errors.New("rollback")
			err = db.Transaction(ctx, func(ctx context.Context) error {
				txUser, err := model.Query[User]().With("articles").Find(ctx, 1)
				if err != nil {
					return err
				}
				if _, err := model.Query[User]().Where("id", "=", 1).Update(ctx, db.Values{"name": "InTx User"}); err != nil {
					return err
				}
				if err := model.Create(ctx, &Article{UserID: 1, AuthorEmail: "user@laravel.com", Title: "InTx Article", Votes: 30}); err != nil {
					return err
				}

				freshUser, err := model.Fresh(ctx, &txUser)
				if err != nil || freshUser.Name != "InTx User" {
					t.Fatalf("in-tx Fresh = (%+v, %v), want InTx User", freshUser, err)
				}
				if err := model.Refresh(ctx, &txUser); err != nil {
					return err
				}
				if txUser.Name != "InTx User" {
					t.Errorf("in-tx Refresh name = %q, want InTx User", txUser.Name)
				}
				if diff := cmp.Diff([]string{"InTx Article", "Primary Article", "Writer Only Article"}, names(txUser.Articles, articleTitle)); diff != "" {
					t.Errorf("in-tx Refresh articles differ (-want +got):\n%s", diff)
				}

				return rollback
			})
			if !errors.Is(err, rollback) {
				t.Fatalf("Transaction returned %v, want rollback", err)
			}
			if count, err := model.Query[Article]().Where("title", "=", "InTx Article").Count(writerCtx); err != nil || count != 0 {
				t.Fatalf("InTx Article count after rollback = (%d, %v), want 0", count, err)
			}
		})
	}
}

func TestDestroyDeletesEachModelWithItsHooksAndEvents(t *testing.T) {
	each(t, func(t *testing.T, conn *db.DB) {
		var heard []string
		ctx := listening(conn.Context(t.Context()), &heard)
		hello, draft := find(t, conn, "hello"), find(t, conn, "draft")

		deleted, err := model.Destroy[Post](ctx, hello.ID, draft.ID, int64(9999))
		if err != nil || deleted != 2 {
			t.Fatalf("Destroy deleted %d (%v), want 2", deleted, err)
		}
		left, err := model.Query[Post]().Pluck[string](ctx, "slug")
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff([]string{"popular"}, left); diff != "" {
			t.Errorf("the posts left differ (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff([]string{"deleted Hello", "deleted Draft"}, heard); diff != "" {
			t.Errorf("Destroy's events differ (-want +got):\n%s", diff)
		}

		// A Deleting hook that refuses rolls back every delete.
		locked := Story{Title: "Locked", Status: "locked"}
		other := Story{Title: "Other"}
		for _, s := range []*Story{&locked, &other} {
			if err := model.Create(event.Muted(ctx), s); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := model.Destroy[Story](ctx, other.ID, locked.ID); err == nil {
			t.Error("Destroy deleted a locked story")
		}
		if n, _ := model.Query[Story]().WhereIn("id", []int64{other.ID, locked.ID}).Count(ctx); n != 2 {
			t.Errorf("after a refused Destroy, %d of the 2 stories are left, want both", n)
		}
	})
}

func TestKeysReturnsTheModelsIDsInOrder(t *testing.T) {
	posts := []Post{{ID: 3}, {ID: 1}, {ID: 2}}
	if diff := cmp.Diff([]any{int64(3), int64(1), int64(2)}, model.Keys(posts)); diff != "" {
		t.Errorf("Keys differ (-want +got):\n%s", diff)
	}
}
