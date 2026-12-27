package biz

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPasswordLoginDummyHashFails 检查假哈希算不出来时登录返回这个错误，不当成密码不对，也不放人进去。
func TestPasswordLoginDummyHashFails(t *testing.T) {
	errHash := errors.New("hash failed")
	original := dummyPasswordHash
	defer func() { dummyPasswordHash = original }()
	dummyPasswordHash = func() (string, error) { return "", errHash }

	uc := NewTokenUsecase(nil, nil, time.Hour, nil)
	pair, err := uc.PasswordLogin(t.Context(), nil, nil, dummyPassword)
	require.ErrorIs(t, err, errHash)
	assert.Nil(t, pair)
}
