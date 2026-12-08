package binary

import (
	"encoding/binary"
	"errors"
	"fmt"
	"reflect"
	"unicode/utf8"
)

var (
	ErrUnsupportedType = errors.New("unsupported binary type")
	ErrInvalidEncoding = errors.New("invalid binary encoding")
	ErrLimitExceeded   = errors.New("binary resource limit exceeded")
)

// Schema describes wire layout, independently of Go names and memory layout.
type Schema struct {
	Kind   string  `json:"kind"`
	Len    uint32  `json:"len,omitempty"`
	Elem   *Schema `json:"elem,omitempty"`
	Fields []Field `json:"fields,omitempty"`
}
type Field struct {
	Name string `json:"name"`
	Type Schema `json:"type"`
}
type Limits struct{ MaxBytes, MaxDepth, MaxNodes, MaxTypeNodes, MaxFields, MaxTypeBytes, MaxAlloc int }

func DefaultLimits() Limits { return Limits{65536, 32, 65536, 4096, 256, 16384, 1048576} }

// Codec owns one operation or argument-list budget. It must not be shared concurrently.
// Charge is called before bounded work and allocations; it may abort by panicking.
type Codec struct {
	Limits                                Limits
	Charge                                func(uint64)
	nodes, types, typeBytes, alloc, bytes int
}

func NewCodec(charge func(uint64)) *Codec {
	c := &Codec{Limits: DefaultLimits(), Charge: charge}
	c.pay(20)
	return c
}
func (c *Codec) pay(n int) {
	if c.Charge != nil {
		c.Charge(uint64(n))
	}
}
func (c *Codec) reserve(n int) error {
	if n < 0 || n > c.Limits.MaxAlloc-c.alloc {
		return ErrLimitExceeded
	}
	c.alloc += n
	return nil
}
func (c *Codec) node(depth int) error {
	if depth > c.Limits.MaxDepth || c.nodes >= c.Limits.MaxNodes {
		return ErrLimitExceeded
	}
	c.pay(5)
	c.nodes++
	return nil
}
func (c *Codec) typeNode(depth, n int) error {
	if depth > c.Limits.MaxDepth || c.types >= c.Limits.MaxTypeNodes || n > c.Limits.MaxTypeBytes-c.typeBytes {
		return ErrLimitExceeded
	}
	c.pay(5 + n)
	c.types++
	c.typeBytes += n
	return c.reserve(n)
}
func scalarSize(k string) int {
	switch k {
	case "bool", "int8", "uint8":
		return 1
	case "int16", "uint16":
		return 2
	case "int32", "uint32":
		return 4
	case "int64", "uint64":
		return 8
	}
	return 0
}
func (c *Codec) Schema(t reflect.Type) (Schema, error) {
	return c.schema(t, 1, map[reflect.Type]bool{})
}
func (c *Codec) schema(t reflect.Type, depth int, seen map[reflect.Type]bool) (Schema, error) {
	if e := c.typeNode(depth, 64); e != nil {
		return Schema{}, e
	}
	if t == nil {
		return Schema{}, ErrUnsupportedType
	}
	m := reflect.TypeOf((*BinaryMarshaler)(nil)).Elem()
	u := reflect.TypeOf((*BinaryUnmarshaler)(nil)).Elem()
	if t.Implements(m) || t.Implements(u) || reflect.PointerTo(t).Implements(m) || reflect.PointerTo(t).Implements(u) || seen[t] {
		return Schema{}, ErrUnsupportedType
	}
	seen[t] = true
	defer delete(seen, t)
	s := Schema{Kind: t.Kind().String()}
	if scalarSize(s.Kind) > 0 || s.Kind == "string" {
		return s, nil
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		if t.Kind() == reflect.Array {
			if uint64(t.Len()) > uint64(c.Limits.MaxNodes) {
				return s, ErrLimitExceeded
			}
			s.Len = uint32(t.Len())
		}
		e, err := c.schema(t.Elem(), depth+1, seen)
		s.Elem = &e
		return s, err
	case reflect.Struct:
		if t.NumField() > c.Limits.MaxFields {
			return s, ErrLimitExceeded
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.PkgPath != "" || f.Anonymous {
				return s, ErrUnsupportedType
			}
			if _, ok := f.Tag.Lookup("binary"); ok {
				return s, ErrUnsupportedType
			}
			if e := c.reserve(len(f.Name) + 32); e != nil {
				return s, e
			}
			c.typeBytes += len(f.Name)
			if c.typeBytes > c.Limits.MaxTypeBytes {
				return s, ErrLimitExceeded
			}
			c.pay(len(f.Name))
			x, e := c.schema(f.Type, depth+1, seen)
			if e != nil {
				return s, e
			}
			s.Fields = append(s.Fields, Field{f.Name, x})
		}
		return s, nil
	}
	return s, fmt.Errorf("%w: %s", ErrUnsupportedType, t)
}

// CheckSchema bounds even untrusted descriptors before traversal or comparison.
func (c *Codec) CheckSchema(s Schema) error { return c.checkSchema(s, 1) }
func (c *Codec) checkSchema(s Schema, d int) error {
	if e := c.typeNode(d, 64+len(s.Kind)); e != nil {
		return e
	}
	if scalarSize(s.Kind) > 0 || s.Kind == "string" || s.Kind == "unit" {
		if s.Elem != nil || len(s.Fields) > 0 || s.Len != 0 {
			return ErrUnsupportedType
		}
		return nil
	}
	switch s.Kind {
	case "slice", "array":
		if s.Elem == nil || len(s.Fields) > 0 || s.Elem.Kind == "unit" || s.Kind == "slice" && s.Len != 0 {
			return ErrUnsupportedType
		}
		if uint64(s.Len) > uint64(c.Limits.MaxNodes) {
			return ErrLimitExceeded
		}
		return c.checkSchema(*s.Elem, d+1)
	case "struct":
		if s.Elem != nil || s.Len != 0 || len(s.Fields) > c.Limits.MaxFields {
			return ErrUnsupportedType
		}
		names := map[string]bool{}
		for _, f := range s.Fields {
			if e := c.typeNode(d+1, len(f.Name)+32); e != nil {
				return e
			}
			if f.Name == "" || !utf8.ValidString(f.Name) || names[f.Name] || f.Type.Kind == "unit" {
				return ErrUnsupportedType
			}
			names[f.Name] = true
			if e := c.checkSchema(f.Type, d+1); e != nil {
				return e
			}
		}
		return nil
	}
	return ErrUnsupportedType
}
func EqualSchema(a, b Schema) bool {
	// A bounded comparison also protects callers using in-memory cyclic descriptors.
	if NewCodec(nil).CheckSchema(a) != nil || NewCodec(nil).CheckSchema(b) != nil {
		return false
	}
	return equalSchema(a, b)
}
func equalSchema(a, b Schema) bool {
	if a.Kind != b.Kind || a.Len != b.Len || len(a.Fields) != len(b.Fields) || (a.Elem == nil) != (b.Elem == nil) {
		return false
	}
	if a.Elem != nil && !equalSchema(*a.Elem, *b.Elem) {
		return false
	}
	for i, f := range a.Fields {
		g := b.Fields[i]
		if f.Name != g.Name || !equalSchema(f.Type, g.Type) {
			return false
		}
	}
	return true
}
func (c *Codec) addBytes(n int) error {
	if n < 0 || n > c.Limits.MaxBytes-c.bytes {
		return ErrLimitExceeded
	}
	c.pay(n)
	c.bytes += n
	return nil
}

// Marshal validates type, values and all allocation/output budgets before the
// existing encoder can allocate buffers or invoke any user-defined hook.
func (c *Codec) Marshal(v any) ([]byte, error) {
	rv := reflect.ValueOf(v)
	s, e := c.Schema(reflect.TypeOf(v))
	if e != nil {
		return nil, e
	}
	start := c.bytes
	if e = c.value(rv, s, 1); e != nil {
		return nil, e
	}
	if e = c.reserve(3 * (c.bytes - start)); e != nil {
		return nil, e
	}
	return Marshal(v)
}
func (c *Codec) value(v reflect.Value, s Schema, d int) error {
	if e := c.node(d); e != nil {
		return e
	}
	if n := scalarSize(s.Kind); n > 0 {
		return c.addBytes(n)
	}
	switch s.Kind {
	case "string":
		if e := c.addBytes(4 + v.Len()); e != nil {
			return e
		}
		if !utf8.ValidString(v.String()) {
			return ErrInvalidEncoding
		}
		return nil
	case "struct":
		for i, f := range s.Fields {
			if e := c.value(v.Field(i), f.Type, d+1); e != nil {
				return e
			}
		}
		return nil
	case "slice", "array":
		n := v.Len()
		if n > c.Limits.MaxNodes-c.nodes {
			return ErrLimitExceeded
		}
		if s.Kind == "slice" || s.Elem.Kind == "uint8" {
			if e := c.addBytes(4); e != nil {
				return e
			}
		}
		for i := 0; i < n; i++ {
			if e := c.value(v.Index(i), *s.Elem, d+1); e != nil {
				return e
			}
		}
		return nil
	}
	return ErrUnsupportedType
}

// Validate checks payload without allocating decoded values. It shares the
// receiver's byte/node/allocation budget with other arguments in a call.
func (c *Codec) Validate(s Schema, data []byte) error {
	if e := c.CheckSchema(s); e != nil {
		return e
	}
	if len(data) > c.Limits.MaxBytes-c.bytes {
		return ErrLimitExceeded
	}
	pos := 0
	if e := c.scan(s, data, &pos, 1); e != nil {
		return e
	}
	if pos != len(data) {
		return ErrInvalidEncoding
	}
	return nil
}
func (c *Codec) take(data []byte, p *int, n int) ([]byte, error) {
	if n < 0 || n > len(data)-*p {
		return nil, ErrInvalidEncoding
	}
	if e := c.addBytes(n); e != nil {
		return nil, e
	}
	b := data[*p : *p+n]
	*p += n
	return b, nil
}
func (c *Codec) scan(s Schema, data []byte, p *int, d int) error {
	if e := c.node(d); e != nil {
		return e
	}
	if n := scalarSize(s.Kind); n > 0 {
		b, e := c.take(data, p, n)
		if e != nil {
			return e
		}
		if s.Kind == "bool" && b[0] > 1 {
			return ErrInvalidEncoding
		}
		return c.reserve(n)
	}
	switch s.Kind {
	case "unit":
		return nil
	case "string":
		h, e := c.take(data, p, 4)
		if e != nil {
			return e
		}
		n := uint64(binary.LittleEndian.Uint32(h))
		if n > uint64(len(data)-*p) {
			return ErrInvalidEncoding
		}
		if e = c.reserve(24 + int(n)*2); e != nil {
			return e
		}
		b, e := c.take(data, p, int(n))
		if e != nil {
			return e
		}
		if !utf8.Valid(b) {
			return ErrInvalidEncoding
		}
		return nil
	case "struct":
		for _, f := range s.Fields {
			if e := c.scan(f.Type, data, p, d+1); e != nil {
				return e
			}
		}
		return nil
	case "slice", "array":
		n := uint64(s.Len)
		if s.Kind == "slice" || s.Elem.Kind == "uint8" {
			h, e := c.take(data, p, 4)
			if e != nil {
				return e
			}
			n = uint64(binary.LittleEndian.Uint32(h))
			if s.Kind == "array" && n != uint64(s.Len) {
				return ErrInvalidEncoding
			}
		}
		if n > uint64(c.Limits.MaxNodes-c.nodes) {
			return ErrLimitExceeded
		}
		if n == 0 {
			if s.Kind == "slice" {
				return c.reserve(24)
			}
			return nil
		}
		size, e := logicalSize(*s.Elem, c.Limits.MaxAlloc)
		if e != nil {
			return e
		}
		if size > 0 && n > uint64((c.Limits.MaxAlloc-c.alloc)/size) {
			return ErrLimitExceeded
		}
		if s.Kind == "slice" {
			if e = c.reserve(24 + int(n)*size); e != nil {
				return e
			}
		}
		for i := uint64(0); i < n; i++ {
			if e = c.scan(*s.Elem, data, p, d+1); e != nil {
				return e
			}
		}
		return nil
	}
	return ErrUnsupportedType
}
func logicalSize(s Schema, max int) (int, error) {
	if n := scalarSize(s.Kind); n > 0 {
		return n, nil
	}
	switch s.Kind {
	case "string", "slice":
		return 24, nil
	case "struct":
		n := 0
		for _, f := range s.Fields {
			k, e := logicalSize(f.Type, max)
			if e != nil || k > max-n {
				return 0, ErrLimitExceeded
			}
			n += k
		}
		return n, nil
	case "array":
		if s.Len == 0 {
			return 0, nil
		}
		k, e := logicalSize(*s.Elem, max)
		if e != nil || k > 0 && uint64(s.Len) > uint64(max/k) {
			return 0, ErrLimitExceeded
		}
		return int(s.Len) * k, nil
	}
	return 0, ErrUnsupportedType
}
func (c *Codec) Unmarshal(data []byte, out any) error {
	v := reflect.ValueOf(out)
	if !v.IsValid() || v.Kind() != reflect.Pointer || v.IsNil() {
		return ErrUnsupportedType
	}
	s, e := c.Schema(v.Type().Elem())
	if e != nil {
		return e
	}
	if e = c.Validate(s, data); e != nil {
		return e
	}
	// Decode into a fresh target: failed operations never partially mutate out.
	tmp := reflect.New(v.Type().Elem())
	if e = Unmarshal(data, tmp.Interface()); e != nil {
		return e
	}
	v.Elem().Set(tmp.Elem())
	return nil
}
