package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/viper"

	"github.com/qq1060656096/drugox/mlang"
)

// projectFile 是 drugox new 写在新项目根目录的文件，记录生成项目用的 profile，
// drugox module new 按它选样板模块。随项目一起提交。
const projectFile = ".drugox.yaml"

// projectInfo 是 .drugox.yaml 的内容。
type projectInfo struct {
	// Profile 是生成项目用的 profile 名。
	Profile string `mapstructure:"profile"`
}

// marshal 返回写进 .drugox.yaml 的内容。
func (pi projectInfo) marshal() []byte {
	return fmt.Appendf(nil, "# drugox new 生成项目时写入，drugox module new 按 profile 选样板模块。\nprofile: %s\n", pi.Profile)
}

// readProjectInfo 读项目根目录 root 下的 .drugox.yaml，文件不存在时 ok 为 false。
// 不认识的字段忽略：以后的 drugox 往文件里加字段时，旧版本照样能读。
func readProjectInfo(ctx context.Context, root string) (info projectInfo, ok bool, err error) {
	data, err := os.ReadFile(filepath.Join(root, projectFile))
	if errors.Is(err, fs.ErrNotExist) {
		return projectInfo{}, false, nil
	}
	if err != nil {
		return projectInfo{}, false, err
	}
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(bytes.NewReader(data)); err != nil {
		return projectInfo{}, false, fmt.Errorf("%s: %w", projectFile, err)
	}
	if err := v.Unmarshal(&info); err != nil {
		return projectInfo{}, false, fmt.Errorf("%s: %w", projectFile, err)
	}
	if info.Profile == "" {
		return projectInfo{}, false, errors.New(mlang.T(ctx, "{{.File}} has no profile", map[string]any{"File": projectFile}))
	}
	return info, true, nil
}

// moduleProfile 决定 module new 用哪个 profile 的样板：项目根目录 root 有 .drugox.yaml 时用它记录的 profile，
// flag（--profile）不为空时必须和它相同；没有 .drugox.yaml 时（drugox 还不写这个文件时生成的项目）必须传 --profile。
func moduleProfile(ctx context.Context, root, flag string) (string, error) {
	info, ok, err := readProjectInfo(ctx, root)
	switch {
	case err != nil:
		return "", err
	case !ok && flag == "":
		return "", errors.New(mlang.T(ctx, "{{.File}} not found in the project root, so the profile of this project is unknown; pass --profile with the profile the project was generated from",
			map[string]any{"File": projectFile}))
	case !ok:
		return flag, nil
	case flag != "" && flag != info.Profile:
		return "", errors.New(mlang.T(ctx, "--profile {{.Flag}} does not match profile {{.Profile}} recorded in {{.File}}; the template of another profile may not build in this project",
			map[string]any{"Flag": flag, "Profile": info.Profile, "File": projectFile}))
	}
	return info.Profile, nil
}
