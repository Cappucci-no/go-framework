package storage

import (
	"context"
	"io"
	"iter"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/internal/scope"
)

// Put writes contents to path on the default disk of the application in ctx,
// as [Disk.Put] does. It panics if ctx does not carry an application scope.
func Put(ctx context.Context, path string, contents []byte) error {
	return from(ctx, "storage.Put").Put(ctx, path, contents)
}

// Get reads the file at path into memory from the default disk of the
// application in ctx, as [Disk.Get] does. It panics if ctx does not carry an
// application scope.
func Get(ctx context.Context, path string) ([]byte, error) {
	return from(ctx, "storage.Get").Get(ctx, path)
}

// GetWithLimit reads up to limit bytes from path on the default disk of the
// application in ctx, as [Disk.GetWithLimit] does. It panics if ctx does not
// carry an application scope.
func GetWithLimit(ctx context.Context, path string, limit int64) ([]byte, error) {
	return from(ctx, "storage.GetWithLimit").GetWithLimit(ctx, path, limit)
}

// JSON reads and decodes the JSON file at path from the default disk of the
// application in ctx as T, as [Disk.JSON] does:
//
//	settings, err := storage.JSON[Settings](r, "settings.json")
//
// It panics if ctx does not carry an application scope.
func JSON[T any](ctx context.Context, path string) (T, error) {
	return from(ctx, "storage.JSON").JSON[T](ctx, path)
}

// ReadStream opens path for streaming reads on the default disk of the
// application in ctx, as [Disk.ReadStream] does. It panics if ctx does not
// carry an application scope.
func ReadStream(ctx context.Context, path string) (*File, error) {
	return from(ctx, "storage.ReadStream").ReadStream(ctx, path)
}

// WriteStream writes r to path on the default disk of the application in ctx,
// as [Disk.WriteStream] does. It panics if ctx does not carry an application
// scope.
func WriteStream(ctx context.Context, path string, r io.Reader) error {
	return from(ctx, "storage.WriteStream").WriteStream(ctx, path, r)
}

// Exists reports whether a file exists at path on the default disk of the
// application in ctx, as [Disk.Exists] does. It panics if ctx does not carry
// an application scope.
func Exists(ctx context.Context, path string) (bool, error) {
	return from(ctx, "storage.Exists").Exists(ctx, path)
}

// Missing reports whether no file exists at path on the default disk of the
// application in ctx, as [Disk.Missing] does. It panics if ctx does not carry
// an application scope.
func Missing(ctx context.Context, path string) (bool, error) {
	return from(ctx, "storage.Missing").Missing(ctx, path)
}

// Delete removes path from the default disk of the application in ctx, as
// [Disk.Delete] does. It panics if ctx does not carry an application scope.
func Delete(ctx context.Context, path string) error {
	return from(ctx, "storage.Delete").Delete(ctx, path)
}

// Copy copies path to destination on the default disk of the application in
// ctx, as [Disk.Copy] does. It panics if ctx does not carry an application
// scope.
func Copy(ctx context.Context, path, destination string) error {
	return from(ctx, "storage.Copy").Copy(ctx, path, destination)
}

// Move moves path to destination on the default disk of the application in
// ctx, as [Disk.Move] does. It panics if ctx does not carry an application
// scope.
func Move(ctx context.Context, path, destination string) error {
	return from(ctx, "storage.Move").Move(ctx, path, destination)
}

// CopyToDisk copies path from the default disk of the application in ctx to
// another disk, as [Disk.CopyToDisk] does. It panics if ctx does not carry an
// application scope.
func CopyToDisk(ctx context.Context, path string, to *Disk, as string) error {
	return from(ctx, "storage.CopyToDisk").CopyToDisk(ctx, path, to, as)
}

// MoveToDisk moves path from the default disk of the application in ctx to
// another disk, as [Disk.MoveToDisk] does. It panics if ctx does not carry an
// application scope.
func MoveToDisk(ctx context.Context, path string, to *Disk, as string) error {
	return from(ctx, "storage.MoveToDisk").MoveToDisk(ctx, path, to, as)
}

// Size returns the size in bytes of path on the default disk of the
// application in ctx, as [Disk.Size] does. It panics if ctx does not carry an
// application scope.
func Size(ctx context.Context, path string) (int64, error) {
	return from(ctx, "storage.Size").Size(ctx, path)
}

// LastModified returns the last modification time of path on the default disk
// of the application in ctx, as [Disk.LastModified] does. It panics if ctx
// does not carry an application scope.
func LastModified(ctx context.Context, path string) (time.Time, error) {
	return from(ctx, "storage.LastModified").LastModified(ctx, path)
}

// MimeType returns the content type of path on the default disk of the
// application in ctx, as [Disk.MimeType] does. It panics if ctx does not carry
// an application scope.
func MimeType(ctx context.Context, path string) (string, error) {
	return from(ctx, "storage.MimeType").MimeType(ctx, path)
}

// Stat returns the size, content type, and last modification time of path on
// the default disk of the application in ctx, as [Disk.Stat] does. It panics
// if ctx does not carry an application scope.
func Stat(ctx context.Context, path string) (Metadata, error) {
	return from(ctx, "storage.Stat").Stat(ctx, path)
}

// Build creates an on-demand [*Disk] from disk using the application in ctx,
// as [Disk.Build] does. It panics if ctx does not carry an application scope.
func Build(ctx context.Context, disk config.Disk) (*Disk, error) {
	return from(ctx, "storage.Build").Build(disk)
}

// Files lists the files directly inside directory on the default disk of the
// application in ctx, as [Disk.Files] does. It panics if ctx does not carry an
// application scope.
func Files(ctx context.Context, directory string) iter.Seq2[string, error] {
	return from(ctx, "storage.Files").Files(ctx, directory)
}

// AllFiles lists all files recursively inside directory on the default disk of
// the application in ctx, as [Disk.AllFiles] does. It panics if ctx does not
// carry an application scope.
func AllFiles(ctx context.Context, directory string) iter.Seq2[string, error] {
	return from(ctx, "storage.AllFiles").AllFiles(ctx, directory)
}

// Directories lists the subdirectories directly inside directory on the
// default disk of the application in ctx, as [Disk.Directories] does. It
// panics if ctx does not carry an application scope.
func Directories(ctx context.Context, directory string) iter.Seq2[string, error] {
	return from(ctx, "storage.Directories").Directories(ctx, directory)
}

// AllDirectories lists all subdirectories recursively inside directory on the
// default disk of the application in ctx, as [Disk.AllDirectories] does. It
// panics if ctx does not carry an application scope.
func AllDirectories(ctx context.Context, directory string) iter.Seq2[string, error] {
	return from(ctx, "storage.AllDirectories").AllDirectories(ctx, directory)
}

// MakeDirectory creates directory path on the default disk of the application
// in ctx, as [Disk.MakeDirectory] does. It panics if ctx does not carry an
// application scope.
func MakeDirectory(ctx context.Context, path string) error {
	return from(ctx, "storage.MakeDirectory").MakeDirectory(ctx, path)
}

// DirectoryExists reports whether a directory exists at path on the default
// disk of the application in ctx, as [Disk.DirectoryExists] does. It panics if
// ctx does not carry an application scope.
func DirectoryExists(ctx context.Context, path string) (bool, error) {
	return from(ctx, "storage.DirectoryExists").DirectoryExists(ctx, path)
}

// DeleteDirectory removes directory path and its contents on the default disk
// of the application in ctx, as [Disk.DeleteDirectory] does. It panics if ctx
// does not carry an application scope.
func DeleteDirectory(ctx context.Context, path string) error {
	return from(ctx, "storage.DeleteDirectory").DeleteDirectory(ctx, path)
}

// URL returns the public URL for path on the default disk of the application
// in ctx, as [Disk.URL] does. It panics if ctx does not carry an application
// scope.
func URL(ctx context.Context, path string) (string, error) {
	return from(ctx, "storage.URL").URL(ctx, path)
}

// TemporaryURL returns a time-limited download URL for path on the default
// disk of the application in ctx, as [Disk.TemporaryURL] does. It panics if
// ctx does not carry an application scope.
func TemporaryURL(ctx context.Context, path string, lifetime time.Duration) (string, error) {
	return from(ctx, "storage.TemporaryURL").TemporaryURL(ctx, path, lifetime)
}

// TemporaryUploadURL returns a presigned upload request for path on the
// default disk of the application in ctx, as [Disk.TemporaryUploadURL] does.
// It panics if ctx does not carry an application scope.
func TemporaryUploadURL(ctx context.Context, path string, lifetime time.Duration) (SignedRequest, error) {
	return from(ctx, "storage.TemporaryUploadURL").TemporaryUploadURL(ctx, path, lifetime)
}

// Path returns the local filesystem path for path on the default disk of the
// application in ctx, as [Disk.Path] does. It panics if ctx does not carry an
// application scope.
func Path(ctx context.Context, path string) (string, error) {
	return from(ctx, "storage.Path").Path(ctx, path)
}

// from returns the default disk of the application that ctx carries.
// function names the exported function that needed it, for the panic.
func from(ctx context.Context, function string) *Disk {
	return scope.Get[interface{ Storage() *Disk }](ctx, function).Storage()
}

// Use returns a lazy [*Disk] reference that resolves the configured disk named
// name from the context passed to each method call, so callers only pass ctx
// once:
//
//	err := storage.Use("s3").Put(r, "reports/monthly.csv", report)
//
// Methods that do not accept a context, such as [Disk.Open] and [Disk.Build],
// require a resolved disk from [From]. Calling a method on the returned disk
// panics if its context does not carry an application scope or if no disk
// named name is configured.
func Use(name string) *Disk {
	return &Disk{name: name}
}

// in returns d, or for a disk from [Use], the disk it names in the
// application that ctx carries. Each method that reads d's fields calls it
// first, and the methods built on those don't need to.
func (d *Disk) in(ctx context.Context) *Disk {
	if d.driver != nil {
		return d
	}

	return from(ctx, "storage.Use").Disk(d.name)
}
