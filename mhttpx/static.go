package mhttpx

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"syscall"
)

// indexPage 是访问目录时返回的文件。
const indexPage = "index.html"

// Static 返回静态文件处理器：去掉请求路径开头的 prefix，剩下的部分是 fsys 里的文件路径。
// fsys 可以是嵌入的文件（embed.FS，用 fs.Sub 定位到子目录）或者磁盘目录（os.DirFS）：
//
//	r.Handle("/static/*", mhttpx.Static("/static/", fsys))
//
// 访问目录时返回里面的 index.html，没有 index.html 时返回 404，不列出目录里的文件。
// 只接受 GET 和 HEAD，其他方法返回 405。错误都写成 Problem，不认识的错误按 WriteError 返回 500 并记日志。
//
// 响应头 Cache-Control 默认是 no-cache：浏览器可以缓存，每次使用前要确认，文件没变时返回 304。
// 外层的中间件已经设置了 Cache-Control 时沿用。没有修改时间的文件（embed.FS 都是这样）用内容的哈希作 ETag，
// 第一次访问时算好，之后不再重算，所以这样的文件内容不能变。
//
// prefix 是完整的路径，包括外层路由的前缀，要以 / 开头和结尾，否则 panic；fsys 为 nil 时也 panic。
func Static(prefix string, fsys fs.FS) http.Handler {
	if !strings.HasPrefix(prefix, "/") || !strings.HasSuffix(prefix, "/") {
		panic(fmt.Sprintf("mhttpx: static prefix %q must start and end with /", prefix))
	}
	if fsys == nil {
		panic("mhttpx: nil static file system")
	}
	s := &static{prefix: prefix, fsys: fsys}
	return Handle(func(w http.ResponseWriter, r *http.Request) error {
		err := s.serve(w, r)
		if err != nil {
			w.Header().Del("Cache-Control") // 外层给文件设置的缓存时间不能用在错误响应上
		}
		return err
	})
}

// static 是 Static 返回的处理器的数据。
type static struct {
	prefix string
	fsys   fs.FS
	etags  sync.Map // 没有修改时间的文件：文件路径 → ETag
}

// serve 按请求路径找到文件并写响应。返回错误时还没有写响应。
func (s *static) serve(w http.ResponseWriter, r *http.Request) error {
	name, ok := strings.CutPrefix(r.URL.Path, s.prefix)
	name, slash := strings.CutSuffix(name, "/")
	if r.URL.Path == s.prefix {
		name, slash = ".", true
	}
	if !ok || !fs.ValidPath(name) { // ValidPath 拒绝 ..、空的一级等
		return NotFound("")
	}

	info, err := fs.Stat(s.fsys, name)
	if err != nil {
		return staticError(err)
	}
	redirect := false
	if info.IsDir() {
		redirect = !slash
		name = path.Join(name, indexPage)
		if info, err = fs.Stat(s.fsys, name); err != nil {
			return staticError(err)
		}
	} else if slash {
		return NotFound("")
	}
	if !info.Mode().IsRegular() { // 命名管道等打开时会一直阻塞
		return NotFound("")
	}

	// 先确认文件存在再检查方法：不存在的路径不管什么方法都是 404
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		return NewError(http.StatusMethodNotAllowed, "", "")
	}
	if redirect {
		// 目录的地址以 / 结尾，index.html 里的相对链接才正确。跳转到相对地址，外面有反向代理改过前缀时也对
		to := url.URL{Path: path.Base(r.URL.Path) + "/", RawQuery: r.URL.RawQuery}
		w.Header().Set("Location", to.String())
		w.WriteHeader(http.StatusMovedPermanently)
		return nil
	}
	return s.serveFile(w, r, name, info)
}

// serveFile 把文件 name 写成响应，类型识别、304 和范围请求由 http.ServeContent 处理。
func (s *static) serveFile(w http.ResponseWriter, r *http.Request, name string, info fs.FileInfo) error {
	f, err := s.fsys.Open(name)
	if err != nil {
		return staticError(err)
	}
	defer f.Close()

	content, ok := f.(io.ReadSeeker)
	if !ok { // fs.FS 不保证文件能 Seek，如 zip.Reader
		b, err := io.ReadAll(f)
		if err != nil {
			return fmt.Errorf("mhttpx: read static file: %w", err)
		}
		content = bytes.NewReader(b)
	}
	if info.ModTime().IsZero() {
		etag, err := s.etag(name, content)
		if err != nil {
			return fmt.Errorf("mhttpx: hash static file: %w", err)
		}
		w.Header().Set("ETag", etag)
	}
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, name, info.ModTime(), content)
	return nil
}

// etag 返回文件 name 的 ETag，第一次时按内容 content 计算，算完后 content 回到开头。
func (s *static) etag(name string, content io.ReadSeeker) (string, error) {
	if v, ok := s.etags.Load(name); ok {
		return v.(string), nil
	}
	h := sha256.New()
	if _, err := io.Copy(h, content); err != nil {
		return "", err
	}
	if _, err := content.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	etag := `"` + hex.EncodeToString(h.Sum(nil)[:16]) + `"`
	s.etags.Store(name, etag)
	return etag, nil
}

// staticError 把请求路径本身的问题造成的错误转成 404，其他错误原样返回。
// 除了文件不存在，还有路径里带 NUL、某一级太长、把文件当成目录，它们不匹配 fs.ErrNotExist。
func staticError(err error) error {
	for _, target := range []error{fs.ErrNotExist, fs.ErrInvalid, syscall.EINVAL, syscall.ENAMETOOLONG, syscall.ENOTDIR} {
		if errors.Is(err, target) {
			return NotFound("")
		}
	}
	return fmt.Errorf("mhttpx: open static file: %w", err)
}
