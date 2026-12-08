package binary

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
)

type custom int64

func (custom) MarshalBinary() ([]byte, error) { panic("must not execute") }

type nested struct{ N custom }

func TestStrictRejectsMalformed(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		out  any
	}{
		{"string", []byte{5, 0, 0, 0, 'a'}, new(string)},
		{"bytes", []byte{5, 0, 0, 0, 1}, new([]byte)},
		{"bool", []byte{2}, new(bool)},
		{"array", []byte{3, 0, 0, 0, 1, 2, 3}, new([2]byte)},
		{"huge slice", []byte{255, 255, 255, 255}, new([]uint64)},
		{"trailing", make([]byte, 9), new(int64)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := NewCodec(nil).Unmarshal(tc.data, tc.out); err == nil {
				t.Fatal("accepted malformed input")
			}
		})
	}
}
func TestStrictRoundTrip(t *testing.T) {
	type S struct {
		Min    int64
		Max    int64
		Name   string
		Data   []byte
		Values []int64
		Flags  [2]bool
	}
	v := S{-9223372036854775808, 9223372036854775807, "你好", []byte{0, 128, 255}, []int64{-1, 0, 7}, [2]bool{true, false}}
	want, _ := Marshal(v)
	got, e := NewCodec(nil).Marshal(v)
	if e != nil || !bytes.Equal(got, want) {
		t.Fatal(e, got, want)
	}
	var out S
	if e = NewCodec(nil).Unmarshal(got, &out); e != nil || !reflect.DeepEqual(out, v) {
		t.Fatal(e, out)
	}
}
func TestStrictTypesAndBudgets(t *testing.T) {
	for _, v := range []any{int(1), float64(1), nested{}, struct {
		X string `binary:"2"`
	}{}, struct{ x int64 }{}, (*int64)(nil), map[string]int64{}} {
		if _, e := NewCodec(nil).Marshal(v); !errors.Is(e, ErrUnsupportedType) {
			t.Fatalf("%T: %v", v, e)
		}
	}
	if _, e := NewCodec(nil).Marshal(make([]byte, 65537)); !errors.Is(e, ErrLimitExceeded) {
		t.Fatal(e)
	}
	c := NewCodec(nil)
	c.Limits.MaxNodes = 2
	if _, e := c.Marshal([]int64{1, 2}); !errors.Is(e, ErrLimitExceeded) {
		t.Fatal(e)
	}
	c = NewCodec(nil)
	c.Limits.MaxAlloc = 16
	if e := c.Unmarshal([]byte{100, 0, 0, 0}, new([]struct{})); !errors.Is(e, ErrLimitExceeded) {
		t.Fatal(e)
	}
	var gas uint64
	c = NewCodec(func(n uint64) { gas += n })
	if _, e := c.Marshal(int64(7)); e != nil || gas == 0 {
		t.Fatal(e, gas)
	}
}

func TestStrictChargesBeforeUTF8Scan(t *testing.T) {
	var gas uint64
	c := NewCodec(func(n uint64) { gas += n })
	bad := string(append(bytes.Repeat([]byte{'a'}, 50000), 255))
	if _, e := c.Marshal(bad); !errors.Is(e, ErrInvalidEncoding) {
		t.Fatal(e)
	}
	if gas < uint64(len(bad)) {
		t.Fatalf("UTF-8 scan uncharged: %d", gas)
	}
}

func TestStrictZeroElementContainersRoundTrip(t *testing.T) {
	var array [0][65536][3]uint64
	b, e := NewCodec(nil).Marshal(array)
	if e != nil {
		t.Fatal(e)
	}
	if e = NewCodec(nil).Unmarshal(b, &array); e != nil {
		t.Fatal("zero array", e)
	}
	var slice [][65536][3]uint64
	b, e = NewCodec(nil).Marshal(slice)
	if e != nil {
		t.Fatal(e)
	}
	if e = NewCodec(nil).Unmarshal(b, &slice); e != nil {
		t.Fatal("empty slice", e)
	}
	var emptyElements [][0][65536][3]uint64 = make([][0][65536][3]uint64, 100)
	b, e = NewCodec(nil).Marshal(emptyElements)
	if e != nil {
		t.Fatal(e)
	}
	if e = NewCodec(nil).Unmarshal(b, &emptyElements); e != nil {
		t.Fatal("empty elements", e)
	}
}
