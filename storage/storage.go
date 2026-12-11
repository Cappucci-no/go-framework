// Package storage provides a unified API for reading, writing, and serving
// files on local directories, S3-compatible object storage, and read-through
// disks.
//
// Configure your disks in [config.Filesystems]. Package-level functions such as
// [Put], [Get], and [URL] operate on the application's default disk from ctx.
// Call [Use] to target another configured disk by name, or [From] to obtain the
// default [*Disk]:
//
//	if err := storage.Put(r, "reports/monthly.csv", report); err != nil {
//		return web.Fail(err)
//	}
//
//	link, err := storage.Use("public").URL(r, "avatars/1.png")
//
// All storage paths are relative to the disk root and use forward slashes.
// Reading a missing file returns an error matching [fs.ErrNotExist], and
// passing an invalid path (such as one starting with a slash or containing a
// ".." segment) returns an error matching [fs.ErrInvalid].
package storage

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"go.laravel.com/config"
	"go.laravel.com/internal/aws"
	"go.laravel.com/urls"
)

// ErrTooLarge is returned by [Disk.Get], [Disk.GetWithLimit], and [Disk.JSON]
// when a file exceeds the allowed byte limit.
var ErrTooLarge = errors.New("storage: file is too large to read into memory")

// errUnresolved is the error of a method without a context on a disk from
// [Use], which finds its disk only in a call's context.
var errUnresolved = errors.New("storage: a disk from storage.Use finds its disk in each call's context, so this method needs a disk from storage.From(ctx)")

// MaxGet is the maximum number of bytes that [Disk.Get] and [Disk.JSON] read
// into memory (8 MiB).
const MaxGet = 8 << 20

// Disk represents a configured storage destination, such as a local directory,
// an S3-compatible bucket, or a read-through disk backed by a primary and a
// fallback. All methods are safe for concurrent use.
type Disk struct {
	name   string
	driver driver
	disks  *disks
	urls   *urls.Generator
}

// disks are an application's disks, which every [Disk] it returns shares.
type disks struct {
	named    map[string]driver
	basePath string
	logger   *slog.Logger
}

// From returns the default [*Disk] configured by FILESYSTEM_DISK on the
// application in ctx. Call [Disk.Disk] on the returned value to reach other
// named disks:
//
//	link, err := storage.From(r).Disk("public").URL(r, "avatars/1.png")
//
// Public and temporary URLs for local disks use the host of the request in ctx,
// or APP_URL when called outside a request. From panics if ctx does not carry
// an application scope.
func From(ctx context.Context) *Disk {
	return from(ctx, "storage.From")
}

// New initializes all disks declared in cfg and returns the default [*Disk],
// from which [Disk.Disk] reaches every other configured disk. Relative local
// disk roots resolve against basePath, and logger receives non-fatal errors
// logged during read-through promotion. Local disks can generate URLs once
// [Disk.WithURLs] attaches a generator, which [From] does automatically.
//
// New validates every disk in cfg and returns a combined error if any
// configuration is invalid.
func New(cfg config.Filesystems, basePath string, logger *slog.Logger) (*Disk, error) {
	set := &disks{named: map[string]driver{}, basePath: basePath, logger: logger}
	var problems []error

	mounts := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(cfg.Disks)) {
		local, ok := cfg.Disks[name].(config.LocalDisk)
		if !ok || local.Mount == "" {
			continue
		}
		if err := checkMount(local.Mount); err != nil {
			problems = append(problems, fmt.Errorf("storage: the %s disk: %w", name, err))
		}
		if other, taken := mounts[local.Mount]; taken {
			problems = append(problems, fmt.Errorf("storage: the %s and %s disks both mount %s: give one of them another mount", other, name, local.Mount))
		}
		mounts[local.Mount] = name
	}

	for _, name := range slices.Sorted(maps.Keys(cfg.Disks)) {
		if _, err := set.resolve(cfg.Disks, name, nil); err != nil {
			problems = append(problems, fmt.Errorf("storage: %w", err))
		}
	}
	if _, ok := cfg.Disks[cfg.Default]; !ok {
		problems = append(problems, fmt.Errorf("storage: FILESYSTEM_DISK is set to %q, which isn't a disk in config.Filesystems.Disks", cfg.Default))
	}
	if err := errors.Join(problems...); err != nil {
		return nil, err
	}

	return &Disk{name: cfg.Default, driver: set.named[cfg.Default], disks: set}, nil
}

// resolve opens the named disk, after the disks a read-through disk reads
// from.
func (set *disks) resolve(cfg map[string]config.Disk, name string, visiting []string) (driver, error) {
	if opened, ok := set.named[name]; ok {
		return opened, nil
	}
	if slices.Contains(visiting, name) {
		return nil, fmt.Errorf("a read-through cycle reaches the %s disk again", name)
	}
	disk, ok := cfg[name]
	if !ok {
		return nil, fmt.Errorf("there's no disk named %s in config.Filesystems.Disks", name)
	}

	opened, err := set.open(disk, func(other string) (driver, error) {
		return set.resolve(cfg, other, append(visiting, name))
	})
	if err != nil {
		return nil, fmt.Errorf("the %s disk: %w", name, err)
	}
	set.named[name] = opened

	return opened, nil
}

func (set *disks) open(disk config.Disk, named func(name string) (driver, error)) (driver, error) {
	switch disk := disk.(type) {
	case config.LocalDisk:
		if disk.Root == "" {
			return nil, errors.New("a local disk needs a root")
		}
		root := disk.Root
		if !filepath.IsAbs(root) {
			root = filepath.Join(set.basePath, root)
		}

		return &local{root: root, mount: disk.Mount, public: disk.Public}, nil
	case config.S3Disk:
		return newS3(disk)
	case config.CloudDisk:
		return newCloud(disk)
	case config.ReadThroughDisk:
		primary, err := named(disk.Primary)
		if err != nil {
			return nil, err
		}
		fallback, err := named(disk.Fallback)
		if err != nil {
			return nil, err
		}

		return &readThrough{primary: primary, fallback: fallback, promotion: disk.Promotion, logger: set.logger}, nil
	}

	return nil, fmt.Errorf("%T isn't a kind of disk", disk)
}

// checkMount reports a mount that isn't a plain path below the root.
func checkMount(mount string) error {
	segments := strings.Split(mount, "/")
	bad := !strings.HasPrefix(mount, "/") || strings.HasSuffix(mount, "/") || strings.ContainsAny(mount, "?#%{}\\") ||
		slices.ContainsFunc(segments[1:], func(segment string) bool { return segment == "" || segment == "." || segment == ".." })
	if bad {
		return fmt.Errorf("the mount %q isn't a URL path below the root, such as /storage", mount)
	}

	return nil
}

// Disk returns the configured [*Disk] named name. It panics if
// [config.Filesystems.Disks] does not define a disk with that name.
func (d *Disk) Disk(name string) *Disk {
	if d.driver == nil {
		return Use(name)
	}
	opened, ok := d.disks.named[name]
	if !ok {
		panic(fmt.Sprintf("storage: there's no disk named %s in config.Filesystems.Disks", name))
	}

	return &Disk{name: name, driver: opened, disks: d.disks, urls: d.urls}
}

// Build constructs an on-demand [*Disk] from disk without adding it to
// [config.Filesystems], such as for a directory passed to a console command. A
// [config.ReadThroughDisk] may reference the application's configured disks.
// Built disks are not served over HTTP, so Build returns an error if a local
// disk specifies a Mount. Built disks do not support [Disk.URL] or
// [Disk.TemporaryURL], though handlers can still serve their files with
// web.DiskDownload. Build returns an error if called on a lazy disk from [Use].
func (d *Disk) Build(disk config.Disk) (*Disk, error) {
	if d.driver == nil {
		return nil, errUnresolved
	}
	if local, ok := disk.(config.LocalDisk); ok && local.Mount != "" {
		return nil, errors.New("storage: a built disk isn't served, so it can't have a mount")
	}
	opened, err := d.disks.open(disk, func(name string) (driver, error) {
		if named, ok := d.disks.named[name]; ok {
			return named, nil
		}

		return nil, fmt.Errorf("there's no disk named %s in config.Filesystems.Disks", name)
	})
	if err != nil {
		return nil, fmt.Errorf("storage: %w", err)
	}

	return &Disk{driver: opened, disks: d.disks, urls: d.urls}, nil
}

// WithURLs returns a shallow copy of d that uses g to build and sign URLs for
// local disks. [From] attaches the application's URL generator automatically.
func (d *Disk) WithURLs(g *urls.Generator) *Disk {
	clone := *d
	clone.urls = g

	return &clone
}

// ReadStream opens the file at path for streaming reads, regardless of file
// size. Close the returned [*File] when done. On a read-through disk, reading a
// file from the fallback promotes it to the primary according to the disk's
// promotion policy. ReadStream returns an error matching [fs.ErrNotExist] if
// the file does not exist, or [fs.ErrInvalid] if path is invalid.
func (d *Disk) ReadStream(ctx context.Context, path string) (*File, error) {
	d = d.in(ctx)
	path, err := clean("open", path, false)
	if err != nil {
		return nil, err
	}

	return d.driver.open(ctx, path)
}

// WriteStream writes all bytes from r to path, creating parent directories as
// needed and replacing any existing file. Local disks write to a temporary file
// and rename it into place after r reaches EOF so readers never observe a
// partial file, and restrict permissions to the application user unless
// [config.LocalDisk.Public] is true. S3 disks upload streams larger than 8 MiB
// using multipart uploads in 8 MiB parts.
func (d *Disk) WriteStream(ctx context.Context, path string, r io.Reader) error {
	d = d.in(ctx)
	path, err := clean("write", path, false)
	if err != nil {
		return err
	}

	return d.driver.write(ctx, path, r)
}

// Put writes contents to path, replacing any existing file at that location.
func (d *Disk) Put(ctx context.Context, path string, contents []byte) error {
	return d.WriteStream(ctx, path, bytes.NewReader(contents))
}

// Get reads the file at path into memory, up to [MaxGet] bytes. It returns
// [ErrTooLarge] if the file exceeds [MaxGet] bytes. For larger files, use
// [Disk.GetWithLimit] or [Disk.ReadStream].
func (d *Disk) Get(ctx context.Context, path string) ([]byte, error) {
	return d.GetWithLimit(ctx, path, MaxGet)
}

// GetWithLimit reads the file at path into memory, up to limit bytes. It
// returns [ErrTooLarge] if the file is larger than limit or grows past limit
// while being read.
func (d *Disk) GetWithLimit(ctx context.Context, path string, limit int64) ([]byte, error) {
	file, err := d.ReadStream(ctx, path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	if file.Size > limit {
		return nil, fmt.Errorf("%w: %s is %d bytes, over the limit of %d", ErrTooLarge, path, file.Size, limit)
	}
	contents, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(contents)) > limit {
		return nil, fmt.Errorf("%w: %s grew past the limit of %d bytes", ErrTooLarge, path, limit)
	}

	return contents, nil
}

// JSON reads the file at path (up to [MaxGet] bytes) and decodes its JSON
// contents as T:
//
//	settings, err := disk.JSON[Settings](ctx, "settings.json")
func (d *Disk) JSON[T any](ctx context.Context, path string) (T, error) {
	var value T
	contents, err := d.Get(ctx, path)
	if err != nil {
		return value, err
	}
	err = json.Unmarshal(contents, &value)

	return value, err
}

// Stat returns the size, content type, and last-modified time of the file at
// path. It returns an error matching [fs.ErrNotExist] if the file does not
// exist.
func (d *Disk) Stat(ctx context.Context, path string) (Metadata, error) {
	d = d.in(ctx)
	path, err := clean("stat", path, false)
	if err != nil {
		return Metadata{}, err
	}

	return d.driver.stat(ctx, path)
}

// Exists reports whether a file exists at path.
func (d *Disk) Exists(ctx context.Context, path string) (bool, error) {
	_, err := d.Stat(ctx, path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}

	return err == nil, err
}

// Missing reports whether no file exists at path.
func (d *Disk) Missing(ctx context.Context, path string) (bool, error) {
	exists, err := d.Exists(ctx, path)

	return !exists, err
}

// Size returns the size in bytes of the file at path.
func (d *Disk) Size(ctx context.Context, path string) (int64, error) {
	metadata, err := d.Stat(ctx, path)

	return metadata.Size, err
}

// LastModified returns the last modification time of the file at path.
func (d *Disk) LastModified(ctx context.Context, path string) (time.Time, error) {
	metadata, err := d.Stat(ctx, path)

	return metadata.LastModified, err
}

// MimeType returns the content type of the file at path, derived from its file
// extension or storage service metadata rather than file contents. It returns
// an empty string if neither provides a content type.
func (d *Disk) MimeType(ctx context.Context, path string) (string, error) {
	metadata, err := d.Stat(ctx, path)

	return metadata.ContentType, err
}

// Delete removes the file at path. Deleting a file that does not exist
// succeeds without error. On a read-through disk, Delete removes the file from
// both the primary and fallback disks.
func (d *Disk) Delete(ctx context.Context, path string) error {
	d = d.in(ctx)
	path, err := clean("delete", path, false)
	if err != nil {
		return err
	}

	return d.driver.delete(ctx, path)
}

// Files returns an iterator over the files directly inside directory. Pass ""
// to list the disk root.
func (d *Disk) Files(ctx context.Context, directory string) iter.Seq2[string, error] {
	return d.list(ctx, directory, false, false)
}

// AllFiles returns an iterator over all files inside directory and its
// subdirectories recursively. Pass "" to list the entire disk.
func (d *Disk) AllFiles(ctx context.Context, directory string) iter.Seq2[string, error] {
	return d.list(ctx, directory, true, false)
}

// Directories returns an iterator over the subdirectories directly inside
// directory. Pass "" to list the disk root.
func (d *Disk) Directories(ctx context.Context, directory string) iter.Seq2[string, error] {
	return d.list(ctx, directory, false, true)
}

// AllDirectories returns an iterator over all subdirectories inside directory
// recursively. Pass "" to list the entire disk.
func (d *Disk) AllDirectories(ctx context.Context, directory string) iter.Seq2[string, error] {
	return d.list(ctx, directory, true, true)
}

func (d *Disk) list(ctx context.Context, directory string, recursive, directories bool) iter.Seq2[string, error] {
	d = d.in(ctx)
	directory, err := clean("list", directory, true)
	if err != nil {
		return func(yield func(string, error) bool) { yield("", err) }
	}

	return d.driver.list(ctx, directory, recursive, directories)
}

// MakeDirectory creates the directory at path along with any missing parent
// directories.
func (d *Disk) MakeDirectory(ctx context.Context, path string) error {
	d = d.in(ctx)
	path, err := clean("mkdir", path, false)
	if err != nil {
		return err
	}

	return d.driver.makeDirectory(ctx, path)
}

// DirectoryExists reports whether a directory exists at path.
func (d *Disk) DirectoryExists(ctx context.Context, path string) (bool, error) {
	d = d.in(ctx)
	path, err := clean("stat", path, false)
	if err != nil {
		return false, err
	}

	return d.driver.directoryExists(ctx, path)
}

// DeleteDirectory removes the directory at path and everything inside it.
// Deleting a directory that does not exist succeeds without error.
func (d *Disk) DeleteDirectory(ctx context.Context, path string) error {
	d = d.in(ctx)
	path, err := clean("delete", path, false)
	if err != nil {
		return err
	}

	return d.driver.deleteDirectory(ctx, path)
}

// URL returns the public URL for path. A public local disk builds URLs under
// its configured mount, an S3 disk uses [config.S3Disk.URL] or its bucket URL,
// and a public Laravel Cloud bucket uses [config.CloudDisk.URL]. A read-through
// disk resolves the URL from whichever underlying disk holds the file. Disks
// without public access, such as a private Laravel Cloud bucket or an unmounted
// local disk, return an error matching [errors.ErrUnsupported].
func (d *Disk) URL(ctx context.Context, path string) (string, error) {
	d = d.in(ctx)
	path, err := clean("url", path, false)
	if err != nil {
		return "", err
	}
	store, err := storeOf(ctx, d.driver, path)
	if err != nil {
		return "", err
	}

	switch store := store.(type) {
	case *local:
		if !store.public || !d.serves(store) {
			return "", fmt.Errorf("storage: the %s disk has no public URLs: %w", d.label(), errors.ErrUnsupported)
		}

		return d.urls.To(store.mount + "/" + escapePath(path)), nil
	case *s3:
		if store.private {
			return "", fmt.Errorf("storage: the %s disk is a private bucket, so its files have only temporary URLs: %w", d.label(), errors.ErrUnsupported)
		}

		// S3 reads a + in a path as a space, so the key is escaped as the
		// requests the disk signs escape it.
		return store.publicURL() + "/" + aws.Escape(path, true), nil
	case unavailable:
		return "", store.err
	}

	return "", fmt.Errorf("storage: the %s disk has no public URLs: %w", d.label(), errors.ErrUnsupported)
}

// TemporaryURL returns a time-limited URL that allows downloading path until
// lifetime elapses. On a local disk, the application signs the URL with its key
// and serves the file from the disk's configured mount. On S3, the URL is
// presigned and sends the browser directly to the bucket. Local disks without a
// mount return an error matching [errors.ErrUnsupported].
func (d *Disk) TemporaryURL(ctx context.Context, path string, lifetime time.Duration) (string, error) {
	d = d.in(ctx)
	path, err := clean("url", path, false)
	if err != nil {
		return "", err
	}
	store, err := storeOf(ctx, d.driver, path)
	if err != nil {
		return "", err
	}
	request, err := d.sign(ctx, store, path, lifetime, false)

	return request.URL, err
}

// TemporaryUploadURL returns a [SignedRequest] that lets a browser upload a
// file directly to path until lifetime elapses, which is useful for large
// uploads such as videos. Pass the returned URL, method, and headers to the
// client unchanged. A read-through disk always targets its primary disk.
func (d *Disk) TemporaryUploadURL(ctx context.Context, path string, lifetime time.Duration) (SignedRequest, error) {
	d = d.in(ctx)
	path, err := clean("url", path, false)
	if err != nil {
		return SignedRequest{}, err
	}

	return d.sign(ctx, writeStore(d.driver), path, lifetime, true)
}

// Path returns the local filesystem path for path on d, for passing to tools
// that require a real file on disk, such as an image library or command-line
// program. Pass "" for the disk's root directory.
//
// On a read-through disk, Path returns the primary disk's path, even for a
// file that so far exists only on the fallback. Neither the file nor its
// parent directories have to exist yet. Disks that aren't local, such as S3 or
// Laravel Cloud buckets, return an error matching [errors.ErrUnsupported].
func (d *Disk) Path(ctx context.Context, path string) (string, error) {
	d = d.in(ctx)
	cleaned, err := clean("path", path, true)
	if err != nil {
		return "", err
	}

	switch store := writeStore(d.driver).(type) {
	case *local:
		return filepath.Join(store.root, filepath.FromSlash(cleaned)), nil
	case unavailable:
		return "", store.err
	default:
		return "", fmt.Errorf("storage: the %s disk isn't a local disk, so it has no filesystem path: %w", d.label(), errors.ErrUnsupported)
	}
}

// SignedRequest describes a presigned HTTP request that a client can send
// directly to a storage disk without routing the file through the application.
type SignedRequest struct {
	// URL is the signed destination URL.
	URL string
	// Method is the HTTP method the client must use (such as PUT).
	Method string
	// Header contains the signed headers the client must send unchanged.
	Header http.Header
}

func (d *Disk) sign(ctx context.Context, store driver, path string, lifetime time.Duration, upload bool) (SignedRequest, error) {
	method, operation := http.MethodGet, "download"
	if upload {
		method, operation = http.MethodPut, "upload"
	}

	switch store := store.(type) {
	case *local:
		if !d.serves(store) {
			return SignedRequest{}, fmt.Errorf("storage: the %s disk has no mount, so it can't have temporary URLs: %w", d.label(), errors.ErrUnsupported)
		}
		link, err := d.urls.TemporarySignedURL(store.mount+"/"+escapePath(path), lifetime, url.Values{"operation": {operation}})

		return SignedRequest{URL: link, Method: method, Header: http.Header{}}, err
	case *s3:
		return store.presign(ctx, method, path, lifetime)
	case unavailable:
		return SignedRequest{}, store.err
	}

	return SignedRequest{}, fmt.Errorf("storage: the %s disk can't have temporary URLs: %w", d.label(), errors.ErrUnsupported)
}

// serves reports whether the application serves store's files at its
// mount, which only its named disks are.
func (d *Disk) serves(store *local) bool {
	if store.mount == "" || d.urls == nil {
		return false
	}
	for _, opened := range d.disks.named {
		if opened == store {
			return true
		}
	}

	return false
}

func (d *Disk) label() string {
	if d.name == "" {
		return "built"
	}

	return d.name
}

// driver is where a disk keeps its files. Paths are clean by the time they
// arrive.
type driver interface {
	open(ctx context.Context, path string) (*File, error)
	stat(ctx context.Context, path string) (Metadata, error)
	write(ctx context.Context, path string, r io.Reader) error
	delete(ctx context.Context, path string) error
	list(ctx context.Context, directory string, recursive, directories bool) iter.Seq2[string, error]
	makeDirectory(ctx context.Context, path string) error
	directoryExists(ctx context.Context, path string) (bool, error)
	deleteDirectory(ctx context.Context, path string) error
}

// unavailable is a disk that can't work, which fails each operation with
// err.
type unavailable struct {
	err error
}

func (u unavailable) open(context.Context, string) (*File, error)    { return nil, u.err }
func (u unavailable) stat(context.Context, string) (Metadata, error) { return Metadata{}, u.err }
func (u unavailable) write(context.Context, string, io.Reader) error { return u.err }
func (u unavailable) delete(context.Context, string) error           { return u.err }
func (u unavailable) makeDirectory(context.Context, string) error    { return u.err }
func (u unavailable) deleteDirectory(context.Context, string) error  { return u.err }
func (u unavailable) directoryExists(context.Context, string) (bool, error) {
	return false, u.err
}
func (u unavailable) list(context.Context, string, bool, bool) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) { yield("", u.err) }
}

// storeOf returns the local or S3 disk that holds the file at path: on a
// read-through disk, the primary when the file is there, and the fallback
// otherwise.
func storeOf(ctx context.Context, d driver, path string) (driver, error) {
	through, ok := d.(*readThrough)
	if !ok {
		return d, nil
	}
	if _, err := through.primary.stat(ctx, path); err == nil {
		return storeOf(ctx, through.primary, path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	return storeOf(ctx, through.fallback, path)
}

// writeStore returns the local or S3 disk that writes land on.
func writeStore(d driver) driver {
	if through, ok := d.(*readThrough); ok {
		return writeStore(through.primary)
	}

	return d
}

// temporaryPrefix starts the names of files a local disk is still writing.
const temporaryPrefix = ".laravel-storage-"

// clean returns path without empty and . segments, or an error that
// matches [fs.ErrInvalid] when it starts with a slash, climbs with .., or
// has a backslash or a control character. Only a directory may be empty,
// for the disk's root.
func clean(op, path string, directory bool) (string, error) {
	invalid := func(reason string) (string, error) {
		return "", &fs.PathError{Op: op, Path: path, Err: fmt.Errorf("%w: %s", fs.ErrInvalid, reason)}
	}
	if strings.HasPrefix(path, "/") || strings.ContainsFunc(path, func(r rune) bool { return r == '\\' || unicode.IsControl(r) }) {
		return invalid("storage paths are relative, with no backslashes or control characters")
	}

	var segments []string
	for segment := range strings.SplitSeq(path, "/") {
		switch {
		case segment == "" || segment == ".":
		case segment == "..":
			return invalid("storage paths can't climb with ..")
		case strings.HasPrefix(segment, temporaryPrefix):
			return invalid("the " + temporaryPrefix + " prefix is kept for files that are still being written")
		default:
			segments = append(segments, segment)
		}
	}
	if len(segments) == 0 && !directory {
		return invalid("the path names no file")
	}

	return strings.Join(segments, "/"), nil
}

// escapePath escapes each of path's segments for a URL.
func escapePath(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}

	return strings.Join(segments, "/")
}
