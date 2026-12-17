package mhttpx

import (
	"bytes"
	"cmp"
	"encoding"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
)

// 自己解码 JSON 的类型：它们的值交给自己的 UnmarshalJSON、UnmarshalText，里面的字段不按结构体检查。
var (
	jsonUnmarshalerType = reflect.TypeFor[json.Unmarshaler]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// unknownFieldPath 在请求体 data 里按解码目标的类型 t 找出第一个结构体里没有的字段，返回它的完整路径，
// 写法和 mvalid 一样，如 shipping_address.town、items[1].sku。encoding/json 的错误只有最后一级的名字 leaf，
// 找到的字段名和 leaf 不一样（比如类型规则和 encoding/json 有出入）或者找不到时返回空字符串。
func unknownFieldPath(data []byte, t reflect.Type, leaf string) string {
	dec := json.NewDecoder(bytes.NewReader(data))
	path, key, found := findUnknown(dec, t, "")
	if !found || key != leaf {
		return ""
	}
	return path
}

// findUnknown 读出 dec 里路径为 at 的下一个值，按类型 t（nil 表示不检查）找结构体里没有的字段。
// ok 为 true 时 path 是它的路径，key 是它在请求体里的名字。读出错时当作没有找到。
func findUnknown(dec *json.Decoder, t reflect.Type, at string) (path, key string, ok bool) {
	tok, err := dec.Token()
	if err != nil {
		return "", "", false
	}
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t != nil && (t.Implements(jsonUnmarshalerType) || reflect.PointerTo(t).Implements(jsonUnmarshalerType) ||
		t.Implements(textUnmarshalerType) || reflect.PointerTo(t).Implements(textUnmarshalerType)) {
		t = nil
	}
	switch tok {
	case json.Delim('{'):
		var fields map[string]reflect.Type
		if t != nil && t.Kind() == reflect.Struct {
			fields = jsonFields(t)
		}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return "", "", false
			}
			k, _ := kt.(string)
			var child reflect.Type
			childPath := k
			switch {
			case fields != nil:
				ft, known := lookupField(fields, k)
				if at != "" {
					childPath = at + "." + k
				}
				if !known {
					return childPath, k, true
				}
				child = ft
			case t != nil && t.Kind() == reflect.Map:
				child = t.Elem()
				if at != "" {
					childPath = at + "[" + k + "]"
				}
			}
			if p, name, ok := findUnknown(dec, child, childPath); ok {
				return p, name, true
			}
		}
		_, _ = dec.Token() // 读掉 '}'
	case json.Delim('['):
		var elem reflect.Type
		if t != nil && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) {
			elem = t.Elem()
		}
		for i := 0; dec.More(); i++ {
			if p, name, ok := findUnknown(dec, elem, at+"["+strconv.Itoa(i)+"]"); ok {
				return p, name, true
			}
		}
		_, _ = dec.Token() // 读掉 ']'
	}
	return "", "", false
}

// lookupField 按 encoding/json 的规则在 fields 里找 JSON 对象的键 key：先找名字完全相同的，再不区分大小写地找。
func lookupField(fields map[string]reflect.Type, key string) (reflect.Type, bool) {
	if t, ok := fields[key]; ok {
		return t, true
	}
	for name, t := range fields {
		if strings.EqualFold(name, key) {
			return t, true
		}
	}
	return nil, false
}

// jsonFields 返回结构体 t 解码时认的字段名和字段类型：名字取 json 标签，没写时用字段名，标签是 "-" 的不要；
// 没写标签名的嵌入结构体的字段提升上来，同名时浅的优先。
func jsonFields(t reflect.Type) map[string]reflect.Type {
	fields := map[string]reflect.Type{}
	level := []reflect.Type{t}
	seen := map[reflect.Type]bool{}
	for len(level) > 0 {
		var next []reflect.Type
		found := map[string]reflect.Type{} // 这一层的字段，这一层都看完了才并进 fields，浅的优先
		for _, st := range level {
			if seen[st] {
				continue
			}
			seen[st] = true
			for i := range st.NumField() {
				f := st.Field(i)
				tag := f.Tag.Get("json")
				if tag == "-" {
					continue
				}
				name, _, _ := strings.Cut(tag, ",")
				ft := f.Type
				if f.Anonymous && name == "" {
					if ft.Kind() == reflect.Pointer {
						ft = ft.Elem()
					}
					if ft.Kind() == reflect.Struct {
						next = append(next, ft)
						continue
					}
				}
				if !f.IsExported() {
					continue
				}
				name = cmp.Or(name, f.Name)
				if _, ok := found[name]; !ok {
					found[name] = f.Type
				}
			}
		}
		for name, ft := range found {
			if _, ok := fields[name]; !ok {
				fields[name] = ft
			}
		}
		level = next
	}
	return fields
}
