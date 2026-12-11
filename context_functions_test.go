package laravel_test

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"go.laravel.com/broadcast"
	"go.laravel.com/queue"
	"go.laravel.com/storage"
)

// TestEveryContextMethodOfAHandleHasAPackageFunction keeps calls such as
// storage.From(r).Put(r, ...) from coming back: each method that takes a
// context, on a handle that a package's From returns, has a package function
// that finds the handle in that context.
func TestEveryContextMethodOfAHandleHasAPackageFunction(t *testing.T) {
	for _, handle := range []struct {
		pkg       string
		typ       reflect.Type
		functions map[string]any
		// without are methods with no function, and why.
		without []string
	}{
		{
			pkg: "storage",
			typ: reflect.TypeFor[*storage.Disk](),
			functions: map[string]any{
				"Put": storage.Put, "Get": storage.Get, "GetWithLimit": storage.GetWithLimit,
				"ReadStream": storage.ReadStream, "WriteStream": storage.WriteStream,
				"Exists": storage.Exists, "Missing": storage.Missing, "Delete": storage.Delete,
				"Copy": storage.Copy, "Move": storage.Move, "CopyToDisk": storage.CopyToDisk, "MoveToDisk": storage.MoveToDisk,
				"Size": storage.Size, "LastModified": storage.LastModified, "MimeType": storage.MimeType, "Stat": storage.Stat,
				"Files": storage.Files, "AllFiles": storage.AllFiles, "Directories": storage.Directories, "AllDirectories": storage.AllDirectories,
				"MakeDirectory": storage.MakeDirectory, "DirectoryExists": storage.DirectoryExists, "DeleteDirectory": storage.DeleteDirectory,
				"URL": storage.URL, "TemporaryURL": storage.TemporaryURL, "TemporaryUploadURL": storage.TemporaryUploadURL, "Path": storage.Path,
			},
		},
		{
			pkg: "queue",
			typ: reflect.TypeFor[*queue.Queue](),
			functions: map[string]any{
				"Dispatch": queue.Dispatch, "DispatchSync": queue.DispatchSync, "Bulk": queue.Bulk,
				"FindBatch": queue.FindBatch, "CancelBatch": queue.CancelBatch, "RetryBatch": queue.RetryBatch, "PruneBatches": queue.PruneBatches,
				"Clear": queue.Clear, "Retry": queue.Retry,
			},
			// Attempt runs a job for queuetest, which wraps it, and
			// queue.Sizes is the type that Sizes returns.
			without: []string{"Attempt", "Sizes"},
		},
		{
			pkg:       "broadcast",
			typ:       reflect.TypeFor[*broadcast.Broadcaster](),
			functions: map[string]any{"Send": broadcast.Send, "SendNow": broadcast.SendNow},
			// broadcast.Event is the interface that events implement, so
			// broadcasting one without its listeners goes through From.
			// Publish is for a broadcast's queued job.
			without: []string{"Event", "Publish"},
		},
	} {
		for method := range handle.typ.Methods() {
			if method.Type.NumIn() < 2 || method.Type.In(1) != reflect.TypeFor[context.Context]() || slices.Contains(handle.without, method.Name) {
				continue
			}
			function, ok := handle.functions[method.Name]
			if !ok {
				t.Errorf("%s.%s takes a context, but package %s has no function %s", handle.typ.Elem(), method.Name, handle.pkg, method.Name)
				continue
			}
			want := slices.Collect(method.Type.Ins())[1:]
			if got := slices.Collect(reflect.TypeOf(function).Ins()); !slices.Equal(got, want) {
				t.Errorf("%s.%s takes %v, want %v as the method does", handle.pkg, method.Name, got, want)
			}
		}
	}
}
