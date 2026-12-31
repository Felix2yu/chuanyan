package store

import "fmt"

// nullJSON 扫描可空 JSON 文本列到 []byte，避免先落到 string 再转 []byte 的二次拷贝。
type nullJSON struct {
	Raw   []byte
	Valid bool
}

func (n *nullJSON) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		n.Raw = nil
		n.Valid = false
	case []byte:
		n.Raw = append(n.Raw[:0], v...)
		n.Valid = true
	case string:
		n.Raw = append(n.Raw[:0], v...)
		n.Valid = true
	default:
		return fmt.Errorf("nullJSON: 不支持的类型 %T", src)
	}
	return nil
}
