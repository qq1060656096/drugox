package mconfig

import (
	"errors"
	"reflect"
)

// Validator 由需要校验自身的配置结构体实现。
type Validator interface {
	// Validate 校验配置，没有问题时返回 nil。
	Validate() error
}

// Validate 依次调用每个 Validator，把所有错误用 errors.Join 合并返回，全部通过时返回 nil。
// 值为 nil 的 Validator（包括 nil 指针）会被跳过。
func Validate(vs ...Validator) error {
	var errs []error
	for _, v := range vs {
		if isNil(v) {
			continue
		}
		if err := v.Validate(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// isNil 判断 v 是否是 nil 接口或装着 nil 指针的接口。
func isNil(v Validator) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	return rv.Kind() == reflect.Pointer && rv.IsNil()
}
