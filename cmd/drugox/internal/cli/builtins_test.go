package cli

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
)

// TestBuiltinCommandNames 检查 builtinCommands 和 app 挂的自带命令一致（help 是 cobra 的，不算）。
func TestBuiltinCommandNames(t *testing.T) {
	var names []string
	for _, c := range app.Command(app.Options{}).Commands() {
		if c.Name() != "help" {
			names = append(names, c.Name())
		}
	}
	assert.ElementsMatch(t, builtinCommands, names)
}

func TestResolveCommands(t *testing.T) {
	tests := []struct {
		name    string
		names   []string
		set     bool
		none    bool
		profile string
		want    []string
		wantErr string
	}{
		{name: "neither", want: nil},
		{name: "in the order of the built-in commands", names: []string{"version", "job", "serve"}, set: true, want: []string{"serve", "job", "version"}},
		{name: "no commands", none: true, want: []string{}},
		{name: "both", names: []string{"job"}, set: true, none: true, wantErr: "--commands and --no-commands cannot be used together"},
		{name: "empty", set: true, wantErr: "--commands needs at least one built-in command; use --no-commands for none"},
		{name: "unknown", names: []string{"job", "help"}, set: true, wantErr: `unknown built-in command "help" in --commands; choose from serve, lang, config, module, route, job, migrate, queue, version, completion`},
		{name: "twice", names: []string{"job", "job"}, set: true, wantErr: `--commands lists "job" twice`},
		{name: "with a profile that has modules", names: []string{"job"}, set: true, profile: "lite", wantErr: "--profile lite cannot be used with --commands or --no-commands: only the empty profile can choose its built-in commands"},
		{name: "with a profile that has some of the commands", none: true, profile: "wecom-bot", wantErr: "--profile wecom-bot cannot be used with --commands or --no-commands: only the empty profile can choose its built-in commands"},
		{name: "with the empty profile", names: []string{"job"}, set: true, profile: "empty", want: []string{"job"}},
		{name: "profile without the flags", profile: "lite", want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := findProfile(t.Context(), tt.profile)
			require.NoError(t, err)
			got, err := resolveCommands(t.Context(), tt.names, tt.set, tt.none, p)
			if tt.wantErr != "" {
				require.ErrorIs(t, err, errInvalidCommands)
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.want == nil, got == nil, "nil means all, an empty slice none")
		})
	}
}

func TestSetBuiltinCommands(t *testing.T) {
	t.Run("some", func(t *testing.T) {
		got, err := setBuiltinCommands([]byte(mainSrc("")), []string{"job", "version"})
		require.NoError(t, err)
		assert.Contains(t, string(got), "\t\tModules: []app.Module{},\n"+
			"\t\t// 发布的程序只挂这些自带命令；make init 等开发、运维用的目标带 -tags drugox_app_all_commands 编译，挂上全部\n"+
			"\t\tBuiltinCommands: []string{\"job\", \"version\"},\n\t}\n")
		// 之后还能注册模块
		got, err = register(got, []registration{{Import: "example.com/demo/internal/module/product", Expr: "product.Module()"}})
		require.NoError(t, err)
		assert.Contains(t, string(got), "Modules: []app.Module{\n\t\t\tproduct.Module(),\n\t\t},")
	})
	t.Run("none", func(t *testing.T) {
		got, err := setBuiltinCommands([]byte(mainSrc("")), []string{})
		require.NoError(t, err)
		assert.Contains(t, string(got), "\t\t// 发布的程序不挂自带命令；")
		assert.Contains(t, string(got), "\t\tBuiltinCommands: []string{},\n")
	})
	t.Run("on one line", func(t *testing.T) {
		src := "package main\n\nimport \"github.com/qq1060656096/drugox/app\"\n\nfunc main() { app.Main(app.Options{Modules: []app.Module{}}) }\n"
		got, err := setBuiltinCommands([]byte(src), []string{"version"})
		require.NoError(t, err)
		assert.Contains(t, string(got), "app.Options{Modules: []app.Module{},\n")
		assert.Contains(t, string(got), "\t\tBuiltinCommands: []string{\"version\"},\n\t})", "it still compiles after gofmt")
	})
	t.Run("already set", func(t *testing.T) {
		once, err := setBuiltinCommands([]byte(mainSrc("")), []string{"job"})
		require.NoError(t, err)
		_, err = setBuiltinCommands(once, []string{"job"})
		assert.ErrorContains(t, err, "app.Options already has BuiltinCommands")
	})
	t.Run("no options", func(t *testing.T) {
		_, err := setBuiltinCommands([]byte("package main\n\nimport \"github.com/qq1060656096/drugox/app\"\n\nvar _ = app.Options{}\n"), []string{"job"})
		assert.ErrorIs(t, err, errCannotRegister)
	})
	assert.True(t, slices.Contains(builtinCommands, "completion"))
}

// TestReadBuiltinCommands 检查从 main.go 读 BuiltinCommands：只认字符串字面量组成的 []string{...}，其他都当作全部挂上。
func TestReadBuiltinCommands(t *testing.T) {
	const head = "package main\n\nimport \"github.com/qq1060656096/drugox/app\"\n\nfunc main() {\n\tapp.Main(app.Options{\n\t\tName: \"demo\",\n\t\tModules: []app.Module{},\n"
	tests := []struct {
		name     string
		field    string
		want     []string
		filtered bool
	}{
		{name: "not set"},
		{name: "list", field: "\t\tBuiltinCommands: []string{\"job\", \"version\"},\n", want: []string{"job", "version"}, filtered: true},
		{name: "empty", field: "\t\tBuiltinCommands: []string{},\n", want: []string{}, filtered: true},
		{name: "nil", field: "\t\tBuiltinCommands: nil,\n"},
		{name: "variable", field: "\t\tBuiltinCommands: commands,\n"},
		{name: "constant in the list", field: "\t\tBuiltinCommands: []string{job},\n"},
		{name: "not strings", field: "\t\tBuiltinCommands: []any{\"job\"},\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, filtered := readBuiltinCommands([]byte(head + tt.field + "\t})\n}\n"))
			assert.Equal(t, tt.filtered, filtered)
			assert.Equal(t, tt.want, got)
		})
	}
	_, filtered := readBuiltinCommands([]byte("package main\n\nfunc main() {"))
	assert.False(t, filtered, "a file that does not parse")
	_, filtered = projectCommands(t.TempDir())
	assert.False(t, filtered, "no main.go")
}
