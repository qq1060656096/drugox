package mhttpx

import (
	"archive/zip"
	"bytes"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// staticFiles 是测试用的静态文件：路径 → 内容。
var staticFiles = map[string]string{
	"index.html":           "<h1>home</h1>",
	"assets/a.css":         "body{}",
	"admin/index.html":     "<h1>admin</h1>",
	"my docs/index.html":   "<h1>docs</h1>",
	"odd/index.html/a.txt": "index.html is a directory",
}

// memStatic 返回内存里的 staticFiles，和 embed.FS 一样没有修改时间。
func memStatic() fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, body := range staticFiles {
		fsys[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return fsys
}

// diskStatic 把 staticFiles 写到临时目录，返回这个目录的 os.DirFS；目录外面放一个 secret.txt。
func diskStatic(t *testing.T) fs.FS {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "secret.txt"), []byte("secret"), 0o600))
	dir := filepath.Join(root, "public")
	for name, body := range staticFiles {
		file := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
		require.NoError(t, os.WriteFile(file, []byte(body), 0o600))
	}
	return os.DirFS(dir)
}

// serveStatic 用 h 处理一个请求，header 是成对的请求头名字和值。
func serveStatic(h http.Handler, method, target string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestStatic(t *testing.T) {
	tests := []struct {
		name         string
		method       string // 默认 GET
		target       string
		wantStatus   int
		wantType     string
		wantBody     string
		wantLocation string
	}{
		{name: "file", target: "/static/assets/a.css", wantStatus: 200, wantType: "text/css; charset=utf-8", wantBody: "body{}"},
		{name: "head", method: http.MethodHead, target: "/static/assets/a.css", wantStatus: 200, wantType: "text/css; charset=utf-8"},
		{name: "root index", target: "/static/", wantStatus: 200, wantType: "text/html; charset=utf-8", wantBody: "<h1>home</h1>"},
		{name: "directory index", target: "/static/admin/", wantStatus: 200, wantType: "text/html; charset=utf-8", wantBody: "<h1>admin</h1>"},
		{name: "index by name", target: "/static/admin/index.html", wantStatus: 200, wantType: "text/html; charset=utf-8", wantBody: "<h1>admin</h1>"},
		{name: "directory without slash", target: "/static/admin?tab=1", wantStatus: 301, wantLocation: "admin/?tab=1"},
		{name: "directory name is escaped", target: "/static/my%20docs", wantStatus: 301, wantLocation: "my%20docs/"},
		{name: "directory without index", target: "/static/assets/", wantStatus: 404},
		{name: "directory without index and slash", target: "/static/assets", wantStatus: 404},
		{name: "index is a directory", target: "/static/odd/", wantStatus: 404},
		{name: "missing file", target: "/static/none.js", wantStatus: 404},
		{name: "file with slash", target: "/static/assets/a.css/", wantStatus: 404},
		{name: "file as directory", target: "/static/assets/a.css/b", wantStatus: 404},
		{name: "outside prefix", target: "/other/assets/a.css", wantStatus: 404},
		{name: "prefix without slash", target: "/static", wantStatus: 404},
		{name: "empty element", target: "/static//assets/a.css", wantStatus: 404},
		{name: "parent directory", target: "/static/../secret.txt", wantStatus: 404},
		{name: "escaped parent directory", target: "/static/..%2fsecret.txt", wantStatus: 404},
		{name: "nul byte", target: "/static/a%00.css", wantStatus: 404},
		{name: "name too long", target: "/static/" + strings.Repeat("a", 5000), wantStatus: 404},
		{name: "post", method: http.MethodPost, target: "/static/assets/a.css", wantStatus: 405},
		{name: "post to directory without slash", method: http.MethodPost, target: "/static/admin", wantStatus: 405},
		{name: "post to missing file", method: http.MethodPost, target: "/static/none.js", wantStatus: 404},
	}
	for name, fsys := range map[string]fs.FS{"memory": memStatic(), "disk": diskStatic(t)} {
		h := Static("/static/", fsys)
		for _, tt := range tests {
			t.Run(name+"/"+tt.name, func(t *testing.T) {
				logs := captureDefaultLog(t)
				method := tt.method
				if method == "" {
					method = http.MethodGet
				}
				rec := serveStatic(h, method, tt.target)

				assert.Equal(t, tt.wantStatus, rec.Code)
				assert.Equal(t, tt.wantLocation, rec.Header().Get("Location"))
				assert.Empty(t, logs.String(), "bad requests must not be logged as errors")
				if tt.wantStatus >= 400 {
					assert.Equal(t, tt.wantStatus, decodeProblem(t, rec).Status)
					assert.Empty(t, rec.Header().Get("Cache-Control"))
				} else {
					assert.Equal(t, tt.wantType, rec.Header().Get("Content-Type"))
					assert.Equal(t, tt.wantBody, rec.Body.String())
				}
				if tt.wantStatus == http.StatusMethodNotAllowed {
					assert.Equal(t, "GET, HEAD", rec.Header().Get("Allow"))
				}
			})
		}
	}
}

func TestStaticRootPrefix(t *testing.T) {
	h := Static("/", memStatic())
	assert.Equal(t, "<h1>home</h1>", serveStatic(h, http.MethodGet, "/").Body.String())
	assert.Equal(t, "body{}", serveStatic(h, http.MethodGet, "/assets/a.css").Body.String())
}

func TestStaticNotModified(t *testing.T) {
	t.Run("etag without modification time", func(t *testing.T) {
		h := Static("/static/", memStatic())
		rec := serveStatic(h, http.MethodGet, "/static/assets/a.css")
		etag := rec.Header().Get("ETag")
		assert.Regexp(t, `^"[0-9a-f]{32}"$`, etag)
		assert.Empty(t, rec.Header().Get("Last-Modified"))
		assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))

		rec = serveStatic(h, http.MethodGet, "/static/assets/a.css", "If-None-Match", etag)
		assert.Equal(t, http.StatusNotModified, rec.Code)
		assert.Empty(t, rec.Body.String())
		assert.Equal(t, etag, rec.Header().Get("ETag"))

		// 别的文件内容不同，ETag 也不同
		assert.NotEqual(t, etag, serveStatic(h, http.MethodGet, "/static/").Header().Get("ETag"))
		// 内容变了的新版本不会返回 304
		changed := memStatic()
		changed["assets/a.css"].Data = []byte("body{color:red}")
		rec = serveStatic(Static("/static/", changed), http.MethodGet, "/static/assets/a.css", "If-None-Match", etag)
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "body{color:red}", rec.Body.String())
	})

	t.Run("last modified on disk", func(t *testing.T) {
		h := Static("/static/", diskStatic(t))
		rec := serveStatic(h, http.MethodGet, "/static/assets/a.css")
		modified := rec.Header().Get("Last-Modified")
		assert.NotEmpty(t, modified)
		assert.Empty(t, rec.Header().Get("ETag"))
		assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))

		rec = serveStatic(h, http.MethodGet, "/static/assets/a.css", "If-Modified-Since", modified)
		assert.Equal(t, http.StatusNotModified, rec.Code)
	})
}

func TestStaticCacheControl(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		Static("/static/", memStatic()).ServeHTTP(w, r)
	})
	rec := serveStatic(h, http.MethodGet, "/static/assets/a.css")
	assert.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"))

	rec = serveStatic(h, http.MethodGet, "/static/none.js")
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Empty(t, rec.Header().Get("Cache-Control"), "errors must not be cached")
}

func TestStaticRange(t *testing.T) {
	h := Static("/static/", memStatic())
	rec := serveStatic(h, http.MethodGet, "/static/assets/a.css", "Range", "bytes=0-3")
	assert.Equal(t, http.StatusPartialContent, rec.Code)
	assert.Equal(t, "bytes 0-3/6", rec.Header().Get("Content-Range"))
	assert.Equal(t, "body", rec.Body.String())
}

// zip.Reader 打开的文件不能 Seek，要先读进内存。
func TestStaticNotSeekable(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.CreateHeader(&zip.FileHeader{Name: "a.css", Modified: time.Date(2026, 1, 2, 3, 4, 6, 0, time.UTC)})
	require.NoError(t, err)
	_, err = f.Write([]byte("body{}"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	require.NoError(t, err)

	rec := serveStatic(Static("/static/", zr), http.MethodGet, "/static/a.css")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "body{}", rec.Body.String())
	assert.Equal(t, "Fri, 02 Jan 2026 03:04:06 GMT", rec.Header().Get("Last-Modified"))
}

// brokenFS 打开任何文件都返回 err。
type brokenFS struct{ err error }

// Open 实现 fs.FS。
func (b brokenFS) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: b.err}
}

func TestStaticUnknownError(t *testing.T) {
	logs := captureDefaultLog(t)
	rec := serveStatic(Static("/static/", brokenFS{errors.New("disk failure")}), http.MethodGet, "/static/a.css")

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, http.StatusInternalServerError, decodeProblem(t, rec).Status)
	assert.NotContains(t, rec.Body.String(), "disk failure")
	assert.Contains(t, logs.String(), "mhttpx: open static file: open a.css: disk failure")
}

func TestStaticPanics(t *testing.T) {
	for _, prefix := range []string{"", "static/", "/static"} {
		assert.Panics(t, func() { Static(prefix, memStatic()) }, prefix)
	}
	assert.PanicsWithValue(t, "mhttpx: nil static file system", func() { Static("/static/", nil) })
}
