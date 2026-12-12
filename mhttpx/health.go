package mhttpx

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"sync"
	"time"
)

// healthTimeout 是每项健康检查的超时时间。
const healthTimeout = 2 * time.Second

// Check 是一项健康检查，返回 nil 表示正常。应该在 ctx 结束时尽快返回。
type Check func(ctx context.Context) error

// healthResponse 是 Health 的响应体。
type healthResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

// Health 返回健康检查处理器：并发执行 checks（key 是检查项名字），每项最多 2 秒，
// 超时按失败处理。全部通过返回 200，否则返回 503，响应体如：
//
//	{"status":"fail","checks":{"db":"ok","redis":"dial tcp 127.0.0.1:6379: connect: connection refused"}}
//
// 失败项的值是错误文本，健康检查地址不要对公网开放。checks 里有 nil 时 panic。
func Health(checks map[string]Check) http.Handler {
	return health(checks, healthTimeout)
}

// health 返回每项检查超时时间为 timeout 的健康检查处理器，见 Health。
func health(checks map[string]Check, timeout time.Duration) http.Handler {
	for name, check := range checks {
		if check == nil {
			panic(fmt.Sprintf("mhttpx: nil health check %q", name))
		}
	}
	checks = maps.Clone(checks)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := healthResponse{Status: "ok", Checks: make(map[string]string, len(checks))}
		var (
			mu sync.Mutex
			wg sync.WaitGroup
		)
		for name, check := range checks {
			wg.Go(func() {
				err := runCheck(r.Context(), check, timeout)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					resp.Status = "fail"
					resp.Checks[name] = err.Error()
					return
				}
				resp.Checks[name] = "ok"
			})
		}
		wg.Wait()

		status := http.StatusOK
		if resp.Status != "ok" {
			status = http.StatusServiceUnavailable
		}
		_ = WriteJSON(w, status, resp)
	})
}

// runCheck 以 timeout 为超时执行 check：check 不理会 ctx 时也在超时后返回 ctx 的错误；
// check panic 时转成错误。
func runCheck(ctx context.Context, check Check, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	done := make(chan error, 1) // 有缓冲：超时返回后 check 结束时不会阻塞
	go func() {
		defer func() {
			if v := recover(); v != nil {
				done <- fmt.Errorf("mhttpx: health check panic: %v", v)
			}
		}()
		done <- check(ctx)
	}()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
