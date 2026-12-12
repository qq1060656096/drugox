package mmigrate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Create 在分组目录 dir 下为模块 module 生成空的迁移文件，返回文件路径。
// 不传 drivers 时生成一个所有数据库通用的 <序号>_<日期>_<name>.<module>._.sql；
// 传了时每个驱动生成一个 <序号>_<日期>_<name>.<module>.<驱动>.sql，共用同一个序号，路径按 drivers 的顺序返回。
// drivers 里可以有 Generic（_），表示同时生成通用文件，给没有专用文件的数据库用。
//
// 序号是 dir 里已有迁移的最大序号加 1，6 位数字，第一个是 000001；日期是 now 换算成 UTC 后的 YYYYMMDD，
// 只用来看文件是哪天建的，不影响执行顺序。迁移只能往前，没有回退用的文件。
// dir 不存在时会创建。name 只能是小写字母、数字、下划线；module 小写字母开头，只能是小写字母、数字、下划线，
// 最长 64 个字符；驱动名只能是小写字母、数字或者 _，重复时也返回 ErrInvalidName。驱动名是否认识要到执行时才检查。
// 文件已存在时返回包装了 fs.ErrExist 的错误，这次已经建好的文件会删掉，不覆盖任何文件。
func Create(dir, module, name string, now time.Time, drivers ...string) ([]string, error) {
	if !migrationNameRE.MatchString(name) {
		return nil, fmt.Errorf("%w: migration %q", ErrInvalidName, name)
	}
	if !moduleNameRE.MatchString(module) || len(module) > maxModuleLen {
		return nil, fmt.Errorf("%w: module %q", ErrInvalidName, module)
	}
	seen := make(map[string]bool, len(drivers))
	for _, d := range drivers {
		if d != Generic && !driverNameRE.MatchString(d) || seen[d] {
			return nil, fmt.Errorf("%w: driver %q", ErrInvalidName, d)
		}
		seen[d] = true
	}
	if len(drivers) == 0 {
		drivers = []string{Generic}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("mmigrate: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("mmigrate: %w", err)
	}
	last := 0
	for _, e := range entries {
		if f, ok := ParseFile(e.Name()); ok {
			last = max(last, f.Version)
		}
	}
	if last >= maxVersion {
		return nil, fmt.Errorf("mmigrate: no version left after %0*d in %s", versionDigits, last, dir)
	}

	f := File{Version: last + 1, Date: now.UTC().Format(dateLayout), Name: name, Module: module}
	paths := make([]string, 0, len(drivers))
	for _, d := range drivers {
		f.Driver = d
		path := filepath.Join(dir, f.String())
		if err := createEmpty(path); err != nil {
			for _, p := range paths {
				err = errors.Join(err, os.Remove(p))
			}
			return nil, fmt.Errorf("mmigrate: %w", err)
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// createEmpty 新建空文件 path，文件已存在时返回包装了 fs.ErrExist 的错误。
func createEmpty(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	return f.Close()
}
