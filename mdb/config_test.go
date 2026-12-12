package mdb_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
)

func TestConfigValidate(t *testing.T) {
	long64 := strings.Repeat("a", 64)
	long65 := strings.Repeat("a", 65)
	tests := []struct {
		name     string
		cfg      mdb.Config
		wantIs   []error  // 期望 errors.Is 能匹配的哨兵错误
		wantErrs []string // 期望的错误，按顺序逐行比较；为空表示没有错误
	}{
		{name: "empty config", cfg: mdb.Config{}},
		{
			name: "valid config",
			cfg: mdb.Config{
				"default": {"default": {Driver: fakeDriverName, DSN: fakeDSN, MaxIdleConns: 10, MaxOpenConns: 100, ConnMaxLifetime: 3600, ConnMaxIdleTime: 600}},
				"business": {
					"cluster_1": fakeConn("test_data_1", "test_data_2"),
					"cluster_2": fakeConn("Test_Data_3", long64),
				},
			},
		},
		{
			name: "different groups may have databases with the same name",
			cfg: mdb.Config{
				"a": {"c1": fakeConn("t1")},
				"b": {"c1": fakeConn("t1")},
			},
		},
		{
			name:     "invalid group name",
			cfg:      mdb.Config{"Bad-Group": {"default": fakeConn()}},
			wantIs:   []error{mdb.ErrInvalidName},
			wantErrs: []string{"database.Bad-Group: mdb: invalid name"},
		},
		{
			name:     "invalid connection name",
			cfg:      mdb.Config{"default": {"Default": fakeConn()}},
			wantIs:   []error{mdb.ErrInvalidName},
			wantErrs: []string{"database.default.Default: mdb: invalid name"},
		},
		{
			name:     "dsn and driver are required",
			cfg:      mdb.Config{"default": {"default": {}}},
			wantErrs: []string{"database.default.default.driver: required", "database.default.default.dsn: required"},
		},
		{
			name:     "driver not registered",
			cfg:      mdb.Config{"default": {"default": {Driver: "pg", DSN: fakeDSN}}},
			wantIs:   []error{mdb.ErrUnknownDriver},
			wantErrs: []string{`database.default.default.driver: mdb: unknown driver "pg"`},
		},
		{
			name: "negative numbers",
			cfg: mdb.Config{"default": {"default": {
				Driver: fakeDriverName, DSN: fakeDSN,
				MaxIdleConns: -1, MaxOpenConns: -1, ConnMaxLifetime: -1, ConnMaxIdleTime: -1,
			}}},
			wantErrs: []string{
				"database.default.default.max_idle_conns: must not be negative",
				"database.default.default.max_open_conns: must not be negative",
				"database.default.default.conn_max_lifetime: must not be negative",
				"database.default.default.conn_max_idle_time: must not be negative",
			},
		},
		{
			name:   "invalid database name",
			cfg:    mdb.Config{"business": {"cluster_1": fakeConn("a-b", "", "a`b", long65)}},
			wantIs: []error{mdb.ErrInvalidName},
			wantErrs: []string{
				`database.business.cluster_1.db_names[0]: mdb: invalid name "a-b"`,
				`database.business.cluster_1.db_names[1]: mdb: invalid name ""`,
				"database.business.cluster_1.db_names[2]: mdb: invalid name \"a`b\"",
				`database.business.cluster_1.db_names[3]: mdb: invalid name "` + long65 + `"`,
			},
		},
		{
			name: "two connections in one group have a database with the same name",
			cfg: mdb.Config{"business": {
				"cluster_1": fakeConn("t1", "t2"),
				"cluster_2": fakeConn("t3", "t1"),
			}},
			wantIs:   []error{mdb.ErrDuplicateDatabase},
			wantErrs: []string{`database.business.cluster_2.db_names[1]: mdb: duplicate database "t1" (already in cluster_1)`},
		},
		{
			name: "db_names on a driver that cannot switch databases is reported once",
			cfg: mdb.Config{"local": {
				"default": {Driver: noUseDriverName, DSN: fakeDSN, DBNames: []string{"t1", "t2"}},
				"plain":   {Driver: noUseDriverName, DSN: fakeDSN}, // 不配 db_names 没问题
			}},
			wantIs:   []error{mdb.ErrUseNotSupported},
			wantErrs: []string{`database.local.default.db_names: mdb: use not supported by driver "fake_nouse"`},
		},
		{
			name:   "database name rejected by the driver",
			cfg:    mdb.Config{"business": {"cluster_1": fakeConn("t1", rejectedPrefix+"t2")}},
			wantIs: []error{mdb.ErrInvalidName},
			wantErrs: []string{
				`database.business.cluster_1.db_names[1]: mdb: invalid name "reject_t2": fake: rejected`,
			},
		},
		{
			name:     "duplicate database name within one connection",
			cfg:      mdb.Config{"business": {"cluster_1": fakeConn("t1", "t1")}},
			wantIs:   []error{mdb.ErrDuplicateDatabase},
			wantErrs: []string{`database.business.cluster_1.db_names[1]: mdb: duplicate database "t1" (already in cluster_1)`},
		},
		{
			name: "all errors are returned at once, sorted by group and connection name",
			cfg: mdb.Config{
				"b": {"c2": {Driver: fakeDriverName}, "c1": fakeConn("x-y")},
				"a": {"c1": {DSN: fakeDSN}},
			},
			wantIs: []error{mdb.ErrInvalidName},
			wantErrs: []string{
				"database.a.c1.driver: required",
				`database.b.c1.db_names[0]: mdb: invalid name "x-y"`,
				"database.b.c2.dsn: required",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if len(tt.wantErrs) == 0 {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Equal(t, tt.wantErrs, strings.Split(err.Error(), "\n"))
			for _, target := range tt.wantIs {
				assert.ErrorIs(t, err, target)
			}
		})
	}
}
