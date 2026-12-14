package kafka

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
)

// errorLines 把 errors.Join 合起来的错误拆成一行一条。
func errorLines(err error) []string {
	if err == nil {
		return nil
	}
	return strings.Split(err.Error(), "\n")
}

func TestValidateConnection(t *testing.T) {
	plain := func(extra map[string]any) map[string]any {
		o := map[string]any{"bootstrap_servers": "127.0.0.1:9092", "client_id": "app", "security_protocol": "PLAINTEXT"}
		for k, v := range extra {
			if v == nil {
				delete(o, k)
			} else {
				o[k] = v
			}
		}
		return o
	}
	sasl := map[string]any{"sasl_mechanism": "SCRAM-SHA-256", "sasl_username": "app", "sasl_password": "secret"}
	with := func(base, extra map[string]any) map[string]any {
		o := map[string]any{}
		for k, v := range base {
			o[k] = v
		}
		for k, v := range extra {
			o[k] = v
		}
		return o
	}
	for _, tc := range []struct {
		name    string
		options map[string]any
		want    []string
	}{
		{"plaintext", plain(nil), nil},
		{"several servers", plain(map[string]any{"bootstrap_servers": "a:9092, b:9092,"}), nil},
		{"ssl", plain(map[string]any{"security_protocol": "SSL"}), nil},
		{"ssl with ca", plain(map[string]any{"security_protocol": "SSL", "ssl_ca_location": "/etc/kafka/ca.pem"}), nil},
		{"sasl plaintext", with(plain(map[string]any{"security_protocol": "SASL_PLAINTEXT"}), sasl), nil},
		{"sasl ssl", with(plain(map[string]any{"security_protocol": "SASL_SSL", "ssl_ca_location": "ca.pem"}), sasl), nil},
		{"sasl plain mechanism", with(plain(map[string]any{"security_protocol": "SASL_SSL"}), with(sasl, map[string]any{"sasl_mechanism": "PLAIN"})), nil},
		{"sasl scram 512", with(plain(map[string]any{"security_protocol": "SASL_SSL"}), with(sasl, map[string]any{"sasl_mechanism": "SCRAM-SHA-512"})), nil},

		{"nothing", nil, []string{
			"bootstrap_servers: required",
			"client_id: required",
			"security_protocol: required, PLAINTEXT, SSL, SASL_PLAINTEXT or SASL_SSL",
		}},
		{"blank servers", plain(map[string]any{"bootstrap_servers": " , "}), []string{"bootstrap_servers: required"}},
		{"unknown protocol", plain(map[string]any{"security_protocol": "sasl_ssl"}), []string{
			`security_protocol: invalid value "sasl_ssl", must be PLAINTEXT, SSL, SASL_PLAINTEXT or SASL_SSL`,
		}},
		{"unknown protocol and mechanism", plain(map[string]any{"security_protocol": "TLS", "sasl_mechanism": "GSSAPI"}), []string{
			`security_protocol: invalid value "TLS", must be PLAINTEXT, SSL, SASL_PLAINTEXT or SASL_SSL`,
			`sasl_mechanism: invalid value "GSSAPI", must be PLAIN, SCRAM-SHA-256 or SCRAM-SHA-512`,
		}},
		{"sasl without credentials", plain(map[string]any{"security_protocol": "SASL_SSL"}), []string{
			"sasl_mechanism: required when security_protocol is SASL_SSL",
			"sasl_username: required when security_protocol is SASL_SSL",
			"sasl_password: required when security_protocol is SASL_SSL",
		}},
		{"sasl with unknown mechanism", with(plain(map[string]any{"security_protocol": "SASL_PLAINTEXT"}), with(sasl, map[string]any{"sasl_mechanism": "scram-sha-256"})), []string{
			`sasl_mechanism: invalid value "scram-sha-256", must be PLAIN, SCRAM-SHA-256 or SCRAM-SHA-512`,
		}},
		{"credentials without sasl", with(plain(nil), sasl), []string{
			"sasl_mechanism: not allowed when security_protocol is PLAINTEXT",
			"sasl_username: not allowed when security_protocol is PLAINTEXT",
			"sasl_password: not allowed when security_protocol is PLAINTEXT",
		}},
		{"password with ssl", plain(map[string]any{"security_protocol": "SSL", "sasl_password": "secret"}), []string{
			"sasl_password: not allowed when security_protocol is SSL",
		}},
		{"ca without tls", plain(map[string]any{"ssl_ca_location": "ca.pem"}), []string{
			"ssl_ca_location: not allowed when security_protocol is PLAINTEXT",
		}},
		{"ca with sasl plaintext", with(plain(map[string]any{"security_protocol": "SASL_PLAINTEXT", "ssl_ca_location": "ca.pem"}), sasl), []string{
			"ssl_ca_location: not allowed when security_protocol is SASL_PLAINTEXT",
		}},
		{"unknown keys", plain(map[string]any{"brokers": "a:9092", "tls": true}), []string{
			"brokers: not supported by the driver",
			"tls: not supported by the driver",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := driver{}.ValidateConnection(tc.options)
			assert.Equal(t, tc.want, errorLines(err))
		})
	}

	t.Run("unknown keys are UnknownOptionError", func(t *testing.T) {
		err := driver{}.ValidateConnection(plain(map[string]any{"dsn": "x"}))
		var unknown *mqueue.UnknownOptionError
		require.ErrorAs(t, err, &unknown)
		assert.Equal(t, "dsn", unknown.Key)
	})
}

func TestValidateProducer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options map[string]any
		want    []string
	}{
		{"all idempotent", map[string]any{"acks": "all", "enable_idempotence": true, "compression_type": "zstd"}, nil},
		{"all without idempotence", map[string]any{"acks": "all", "enable_idempotence": false, "compression_type": "none"}, nil},
		{"leader only", map[string]any{"acks": 1, "enable_idempotence": false, "compression_type": "gzip"}, nil},
		{"strings from the environment", map[string]any{"acks": "1", "enable_idempotence": "false", "compression_type": "snappy"}, nil},
		{"lz4", map[string]any{"acks": "all", "enable_idempotence": "true", "compression_type": "lz4"}, nil},

		{"nothing", nil, []string{
			"acks: required, all or 1",
			"enable_idempotence: required",
			"compression_type: required, none, gzip, snappy, lz4 or zstd",
		}},
		{"acks 0", map[string]any{"acks": 0, "enable_idempotence": false, "compression_type": "none"}, []string{
			`acks: invalid value "0", must be all or 1`,
		}},
		{"acks -1", map[string]any{"acks": -1, "enable_idempotence": true, "compression_type": "none"}, []string{
			`acks: invalid value "-1", must be all or 1`,
		}},
		{"idempotence with acks 1", map[string]any{"acks": 1, "enable_idempotence": true, "compression_type": "none"}, []string{
			"enable_idempotence: must be false when acks is 1, idempotence requires acks to be all",
		}},
		{"unknown compression", map[string]any{"acks": "all", "enable_idempotence": true, "compression_type": "brotli"}, []string{
			`compression_type: invalid value "brotli", must be none, gzip, snappy, lz4 or zstd`,
		}},
		{"unknown key", map[string]any{"acks": "all", "enable_idempotence": true, "compression_type": "none", "linger": "5ms"}, []string{
			"linger: not supported by the driver",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := driver{}.ValidateProducer(tc.options)
			assert.Equal(t, tc.want, errorLines(err))
		})
	}

	t.Run("wrong type", func(t *testing.T) {
		err := driver{}.ValidateProducer(map[string]any{"acks": "all", "enable_idempotence": "maybe", "compression_type": "none"})
		assert.ErrorContains(t, err, "enable_idempotence")
	})
}

func TestValidateNames(t *testing.T) {
	d := driver{}
	for _, name := range []string{"orders", "order.created", "order_created-v2", "A.b_c-9", strings.Repeat("a", 249)} {
		assert.NoError(t, d.ValidateTopic(name), name)
	}
	for name, want := range map[string]string{
		".":                      "cannot be named . or ..",
		"..":                     "cannot be named . or ..",
		strings.Repeat("a", 250): "at most 249 characters",
		"order/created":          "only letters, digits, '.', '_' and '-'",
		"订单":                     "only letters, digits, '.', '_' and '-'",
		"order:created":          "only letters, digits, '.', '_' and '-'",
	} {
		assert.ErrorContains(t, d.ValidateTopic(name), want, name)
	}
	assert.NoError(t, d.ValidateGroup("order.inventory"))
	assert.NoError(t, d.ValidateGroup("GID_订单:1"), "kafka does not restrict the characters of a group id")
}

func TestOpen(t *testing.T) {
	open := func(options map[string]any, producers ...mqueue.ProducerSpec) (mqueue.Conn, error) {
		return driver{}.Open(mqueue.DriverConfig{Name: "main", Options: options, Producers: producers, Logger: slog.New(slog.DiscardHandler)})
	}
	unreachable := map[string]any{"bootstrap_servers": "127.0.0.1:1", "client_id": "app", "security_protocol": "PLAINTEXT"}

	t.Run("does not connect", func(t *testing.T) {
		start := time.Now()
		c, err := open(unreachable, mqueue.ProducerSpec{Name: "p", Options: producerOpts("all", true)})
		require.NoError(t, err, "nothing listens on the address, opening still succeeds")
		assert.Less(t, time.Since(start), 2*time.Second)
		assert.NoError(t, c.Close())
		_, isPrinter := c.(mqueue.SQLPrinter)
		assert.False(t, isPrinter, "kafka has no SQL to print")
	})

	t.Run("nil logger", func(t *testing.T) {
		c, err := driver{}.Open(mqueue.DriverConfig{Name: "main", Options: unreachable})
		require.NoError(t, err)
		assert.NoError(t, c.Close())
	})

	t.Run("invalid options", func(t *testing.T) {
		_, err := open(map[string]any{"client_id": "app", "security_protocol": "PLAINTEXT"})
		assert.ErrorContains(t, err, "bootstrap_servers: required")
		_, err = open(map[string]any{"bootstrap_servers": "a:9092", "client_id": "app", "security_protocol": "PLAINTEXT", "tls": true})
		var unknown *mqueue.UnknownOptionError
		assert.ErrorAs(t, err, &unknown)
	})

	t.Run("invalid address", func(t *testing.T) {
		_, err := open(map[string]any{"bootstrap_servers": "[invalid", "client_id": "app", "security_protocol": "PLAINTEXT"})
		assert.ErrorContains(t, err, "invalid")
	})

	t.Run("invalid producer", func(t *testing.T) {
		_, err := open(unreachable, mqueue.ProducerSpec{Name: "p", Options: map[string]any{"acks": "all"}})
		assert.ErrorContains(t, err, "producer p: enable_idempotence: required")
		_, err = open(unreachable, mqueue.ProducerSpec{Name: "p", Options: map[string]any{"acks": "all", "enable_idempotence": true, "compression_type": "none", "linger": 1}})
		var unknown *mqueue.UnknownOptionError
		require.ErrorAs(t, err, &unknown)
		assert.Equal(t, "linger", unknown.Key)
	})

	t.Run("ca file", func(t *testing.T) {
		ssl := map[string]any{"bootstrap_servers": "127.0.0.1:1", "client_id": "app", "security_protocol": "SSL"}
		c, err := open(ssl)
		require.NoError(t, err, "system roots")
		assert.NoError(t, c.Close())

		ssl["ssl_ca_location"] = filepath.Join(t.TempDir(), "missing.pem")
		_, err = open(ssl)
		assert.ErrorIs(t, err, os.ErrNotExist)
		assert.ErrorContains(t, err, "ssl_ca_location: ")

		empty := filepath.Join(t.TempDir(), "empty.pem")
		require.NoError(t, os.WriteFile(empty, []byte("not a certificate"), 0o600))
		ssl["ssl_ca_location"] = empty
		_, err = open(ssl)
		assert.ErrorContains(t, err, "ssl_ca_location: no PEM certificate found")
	})

	t.Run("unknown producer", func(t *testing.T) {
		c, err := open(unreachable)
		require.NoError(t, err)
		defer c.Close()
		err = c.Send(t.Context(), "nope", []mqueue.Record{{Topic: "orders"}})
		assert.ErrorContains(t, err, `producer "nope" is not configured`)
		assert.False(t, errors.Is(err, mqueue.ErrTopicNotFound))
	})
}

func TestRetention(t *testing.T) {
	for value, want := range map[string]time.Duration{
		"-1":                  0,
		"-2":                  0,
		"0":                   time.Millisecond,
		"1":                   time.Millisecond,
		"604800000":           168 * time.Hour,
		"9223372036854775807": time.Duration(1<<63 - 1),
	} {
		got, ok := parseRetention(value)
		assert.True(t, ok, value)
		assert.Equal(t, want, got, value)
	}
	_, ok := parseRetention("forever")
	assert.False(t, ok)

	assert.Equal(t, "-1", formatRetention(0), "0 means forever, kafka writes it as -1")
	assert.Equal(t, "604800000", formatRetention(168*time.Hour))
	assert.Equal(t, "1", formatRetention(time.Microsecond), "never rounds down to 0, which kafka reads as delete immediately")
}
