package main

import (
	"reflect"
	"testing"
)

func TestStringSliceFlagPreservesURLCommas(t *testing.T) {
	var f stringSliceFlag
	urlWithComma := "https://sub.example.com/api?target=clash&list=jp,sg,us&emoji=true"
	if err := f.Set(urlWithComma); err != nil {
		t.Fatalf("Set URL failed: %v", err)
	}
	if err := f.Set("a.yaml, b.yaml"); err != nil {
		t.Fatalf("Set local paths failed: %v", err)
	}
	want := []string{urlWithComma, "a.yaml", "b.yaml"}
	if !reflect.DeepEqual([]string(f), want) {
		t.Fatalf("got %#v, want %#v", []string(f), want)
	}
}

func TestTruncateRunesUTF8(t *testing.T) {
	if got := truncateRunes("你好世界测试字符串", 4); got != "你好世界" {
		t.Fatalf("got %q, want %q", got, "你好世界")
	}
	if got := truncateRunes("short", 10); got != "short" {
		t.Fatalf("got %q, want %q", got, "short")
	}
}

func TestLimitedBufferCapsSize(t *testing.T) {
	b := newLimitedBuffer(8)
	n, err := b.Write([]byte("12345"))
	if err != nil || n != 5 {
		t.Fatalf("first write: n=%d err=%v", n, err)
	}
	n, err = b.Write([]byte("67890abcdef"))
	if err != nil || n != 11 {
		t.Fatalf("second write: n=%d err=%v", n, err)
	}
	if got := b.String(); got != "12345678" {
		t.Fatalf("got %q, want %q", got, "12345678")
	}
}

func TestNodeResultRoundsZeroFallback(t *testing.T) {
	d := 120
	node := NewNodeResult("JP-01", "vless")
	node.InitialDelay = &d

	if got := node.SuccessRate(); got != 1.0 {
		t.Fatalf("rounds=0 SuccessRate() = %v, want 1.0", got)
	}
	avg, ok := node.AvgDelay()
	if !ok || avg != 120 {
		t.Fatalf("rounds=0 AvgDelay() = (%v, %v), want (120, true)", avg, ok)
	}

	// 若执行了多轮测速且全部超时，不能回退为 100%
	node.RoundDelays = []*int{nil, nil}
	if got := node.SuccessRate(); got != 0 {
		t.Fatalf("all-failed rounds SuccessRate() = %v, want 0", got)
	}
	if _, ok := node.AvgDelay(); ok {
		t.Fatalf("all-failed rounds AvgDelay() should be false")
	}
}
