package mlog

import (
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"runtime/debug"
)

// Err 返回记录错误用的字段 error，对应 Drupal 的 Error::logException()。
// 值是一个组：msg 是 err.Error()，type 是错误的类型，便于按类型检索和告警；
// fmt.Errorf 用 %w 包装的错误只是加了上下文，type 会跳过这几层，取被包装错误的类型，如 *fs.PathError。
// err 为 nil 时返回空 Attr，slog 内置的 handler 会忽略它。
//
//	logger.ErrorContext(ctx, "load order failed", mlog.Err(err))
//	// ... msg="load order failed" error.msg="open a.txt: no such file or directory" error.type=*fs.PathError
func Err(err error) slog.Attr {
	if err == nil {
		return slog.Attr{}
	}
	return slog.Group("error",
		slog.String("msg", err.Error()),
		slog.String("type", errorType(err)),
	)
}

// Recovered 返回记录 panic 用的字段 panic，v 是 recover() 的返回值。
// 值是一个组：value 是 v 的字符串形式，type 是 v 的类型，stack 是当前 goroutine 的调用栈。
// 要在 recover 所在的 defer 函数里调用，这时调用栈里还有 panic 发生的位置
// （对应 Drupal 记录异常时的 backtrace）。
//
//	defer func() {
//		if v := recover(); v != nil {
//			logger.ErrorContext(ctx, "worker panic", mlog.Recovered(v))
//		}
//	}()
func Recovered(v any) slog.Attr {
	return slog.Group("panic",
		slog.String("value", fmt.Sprint(v)),
		slog.String("type", fmt.Sprintf("%T", v)),
		slog.String("stack", string(debug.Stack())),
	)
}

// wrapErrorType 是 fmt.Errorf 只用一个 %w 时返回的错误类型（*fmt.wrapError）。
var wrapErrorType = reflect.TypeOf(fmt.Errorf("%w", errors.New("")))

// errorType 返回 err 的类型名，跳过外层 fmt.Errorf 的 %w 包装。
func errorType(err error) string {
	for reflect.TypeOf(err) == wrapErrorType {
		err = errors.Unwrap(err)
	}
	return fmt.Sprintf("%T", err)
}
