package mdb_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/qq1060656096/drugox/mdb"
)

func TestRegister(t *testing.T) {
	tests := []struct {
		name      string
		driver    string
		d         mdb.Driver
		wantPanic string
	}{
		{name: "nil driver", driver: "nil_driver", d: nil, wantPanic: "mdb: Register driver is nil"},
		{name: "duplicate name", driver: fakeDriverName, d: fakeDriver{}, wantPanic: "mdb: Register called twice for driver fake"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.PanicsWithValue(t, tt.wantPanic, func() { mdb.Register(tt.driver, tt.d) })
		})
	}
	assert.NotContains(t, mdb.Drivers(), "nil_driver", "a registration that panicked must not take effect")
}

func TestDrivers(t *testing.T) {
	got := mdb.Drivers()
	assert.Contains(t, got, fakeDriverName)
	assert.True(t, slices.IsSorted(got), "should be sorted: %v", got)
}
