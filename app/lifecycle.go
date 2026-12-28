package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mdb"
)

// withDefault 只绑定已配置的默认连接。仅使用具名连接的应用自行选择数据库。
func (a *App) withDefault(ctx context.Context) context.Context {
	if a.DB != nil {
		if c, err := a.DB.Default(); err == nil {
			return mdb.Default.WithDB(ctx, c.DB())
		}
	}
	return ctx
}

// Boot 启动应用：
//
//  1. Ping 数据库和 Redis（配了才检查）；
//  2. 按注册顺序调用各模块的 Boot；
//  3. 按注册顺序调用各模块的 Routes，每个模块拿到 a.Router 的一个独立分组。
//
// 某一步失败时立即返回错误，之后仍然要调用 Shutdown 释放资源（只会关闭 Boot 成功的模块）。
// Boot 只能调用一次。
func (a *App) Boot(ctx context.Context) error {
	if a.booted {
		return errors.New("app: already booted")
	}
	a.booted = true

	if a.DB != nil {
		if err := a.DB.Ping(ctx); err != nil {
			return fmt.Errorf("app: ping database: %w", err)
		}
	}
	if a.Redis != nil {
		if err := a.Redis.Ping(ctx); err != nil {
			return fmt.Errorf("app: ping redis: %w", err)
		}
	}
	ctx = a.withDefault(ctx)
	a.routesAdded("")
	for _, m := range a.Modules {
		if m.Boot != nil {
			if err := m.Boot(ctx, a); err != nil {
				return fmt.Errorf("app: boot module %s: %w", m.Name, err)
			}
			a.routesAdded(m.Name) // 模块可能在 Boot 里直接往 a.Router 上注册路由
		}
		a.started++
	}
	for _, m := range a.Modules {
		if m.Routes != nil {
			a.Router.Group(func(r chi.Router) { m.Routes(r, a) })
			a.routesAdded(m.Name)
		}
	}
	return nil
}

// routesAdded 在 a.onRoutes 不为 nil 时调用它，告诉 route list 上一段新增的路由是 owner 注册的。
func (a *App) routesAdded(owner string) {
	if a.onRoutes != nil {
		a.onRoutes(owner)
	}
}

// Run 在 http.addr 上启动 HTTP 服务并阻塞。
// ctx 取消时返回 nil，服务器仍在运行，之后调用 Shutdown 优雅关闭；监听失败或服务出错时返回错误。
//
// 请求的 ctx 继承 ctx 里的值，但不会随 ctx 取消，正在处理的请求由 Shutdown 等待完成。
func (a *App) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.http.Addr) // 不用 ctx：ctx 已取消时也照常启动，再按取消返回 nil
	if err != nil {
		return fmt.Errorf("app: listen %s: %w", a.http.Addr, err)
	}
	httpLog := a.Log.Channel("http")
	srv := &http.Server{
		Handler:           a.mux,
		ReadHeaderTimeout: a.http.ReadHeaderTimeout,
		ReadTimeout:       a.http.ReadTimeout,
		WriteTimeout:      a.http.WriteTimeout,
		IdleTimeout:       a.http.IdleTimeout,
		BaseContext:       func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
		ErrorLog:          slog.NewLogLogger(httpLog.Handler(), slog.LevelError),
	}

	a.mu.Lock()
	if a.server != nil || a.stopped {
		a.mu.Unlock()
		_ = ln.Close()
		return errors.New("app: already running or shut down")
	}
	a.server, a.listener = srv, ln
	a.mu.Unlock()

	httpLog.InfoContext(ctx, "http server started", slog.String("addr", ln.Addr().String()))
	errc := make(chan error, 1) // 有缓冲：Run 返回后 Serve 结束时不会阻塞
	go func() { errc <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		return nil
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("app: serve: %w", err)
	}
}

// Shutdown 关闭应用，和 http.Server.Shutdown 一样用 ctx 控制等待时间：
//
//  1. 优雅关闭 HTTP 服务（Run 过才有），ctx 到期时强制关闭剩下的连接；返回时监听的端口已经释放；
//  2. 按注册顺序的倒序调用 Boot 成功的模块的 Shutdown；
//  3. 依次关闭 cache、redis、database、log。
//
// 某一步出错不影响后面的步骤，所有错误用 errors.Join 汇总。多次调用安全，之后的调用返回第一次的结果。
func (a *App) Shutdown(ctx context.Context) error {
	a.shutdownOnce.Do(func() { a.shutdownErr = a.shutdown(ctx) })
	return a.shutdownErr
}

// shutdown 执行 Shutdown 的各个步骤。
func (a *App) shutdown(ctx context.Context) error {
	var errs []error
	a.mu.Lock()
	srv, ln := a.server, a.listener
	a.stopped = true // 之后的 Run 直接返回错误
	a.mu.Unlock()
	if srv != nil {
		if err := srv.Shutdown(ctx); err != nil {
			_ = srv.Close()
			errs = append(errs, fmt.Errorf("app: shutdown http server: %w", err))
		}
		// Run 在另一个 goroutine 里调用 Serve，ctx 一取消就返回；Serve 还没开始时 srv.Shutdown 不知道这个监听，
		// 要等 Serve 开始后才关掉。这里自己关掉，Shutdown 返回时端口已经释放，可以马上重新监听。
		// Serve 已经关掉它时返回的错误不用管
		_ = ln.Close()
	}
	for i := a.started - 1; i >= 0; i-- {
		m := a.Modules[i]
		if m.Shutdown == nil {
			continue
		}
		if err := m.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("app: shutdown module %s: %w", m.Name, err))
		}
	}
	return errors.Join(append(errs, a.close())...)
}
