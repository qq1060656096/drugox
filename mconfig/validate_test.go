package mconfig

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// validatorFunc 把函数适配成 Validator。
type validatorFunc func() error

func (f validatorFunc) Validate() error { return f() }

// ptrValidator 用指针接收者实现 Validator，nil 指针调用会 panic。
type ptrValidator struct{ err error }

func (p *ptrValidator) Validate() error { return p.err }

func TestValidate(t *testing.T) {
	errA := errors.New("a: name is required")
	errB := errors.New("b: port must be positive")
	ok := validatorFunc(func() error { return nil })

	tests := []struct {
		name    string
		vs      []Validator
		wantErr []error
	}{
		{name: "none", vs: nil},
		{name: "all pass", vs: []Validator{ok, &ptrValidator{}}},
		{name: "nil skipped", vs: []Validator{nil, (*ptrValidator)(nil), ok}},
		{name: "one error", vs: []Validator{ok, &ptrValidator{err: errA}}, wantErr: []error{errA}},
		{
			name:    "all errors reported",
			vs:      []Validator{&ptrValidator{err: errA}, nil, ok, validatorFunc(func() error { return errB })},
			wantErr: []error{errA, errB},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(tt.vs...)
			if len(tt.wantErr) == 0 {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			for _, want := range tt.wantErr {
				assert.ErrorIs(t, err, want)
				assert.ErrorContains(t, err, want.Error())
			}
		})
	}
}
