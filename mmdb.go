package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"os"
	"strings"
)

var mmdbMetadataMarker = []byte("\xab\xcd\xefMaxMind.com")

// MmdbReader 是轻量、并发安全的只读 MaxMind DB (Country.mmdb) 解析器。
type MmdbReader struct {
	buf          []byte
	nodeCount    int
	recordSize   int
	ipVersion    int
	nodeByteSize int
	treeSize     int
	dataBase     int
	ipv4Start    int
}

func LoadMmdbReader(path string) (*MmdbReader, error) {
	if path == "" {
		return nil, errors.New("empty mmdb path")
	}
	buf, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	idx := bytes.LastIndex(buf, mmdbMetadataMarker)
	if idx < 0 {
		return nil, errors.New("mmdb metadata marker not found")
	}
	r := &MmdbReader{buf: buf}
	metaStart := idx + len(mmdbMetadataMarker)
	val, _, err := r.decode(metaStart, metaStart, 0)
	if err != nil {
		return nil, err
	}
	meta, ok := val.(map[string]any)
	if !ok {
		return nil, errors.New("invalid mmdb metadata map")
	}
	r.nodeCount, _ = asInt(meta["node_count"])
	r.recordSize, _ = asInt(meta["record_size"])
	r.ipVersion, _ = asInt(meta["ip_version"])
	if r.nodeCount <= 0 || (r.recordSize != 24 && r.recordSize != 28 && r.recordSize != 32) {
		return nil, fmt.Errorf("unsupported mmdb parameters: nodes=%d recordSize=%d", r.nodeCount, r.recordSize)
	}
	r.nodeByteSize = r.recordSize * 2 / 8
	r.treeSize = r.nodeCount * r.nodeByteSize
	r.dataBase = r.treeSize + 16
	if r.dataBase > len(buf) {
		return nil, errors.New("corrupted mmdb tree size")
	}

	if r.ipVersion == 6 {
		node := 0
		for i := 0; i < 96 && node < r.nodeCount; i++ {
			next, err := r.readRecord(node, 0)
			if err != nil {
				break
			}
			node = next
		}
		r.ipv4Start = node
	}
	return r, nil
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case uint64:
		return int(n), true
	case int32:
		return int(n), true
	case int:
		return n, true
	default:
		return 0, false
	}
}

func (r *MmdbReader) readRecord(node int, bit int) (int, error) {
	off := node * r.nodeByteSize
	if off < 0 || off+r.nodeByteSize > len(r.buf) {
		return 0, errors.New("record offset out of bounds")
	}
	b := r.buf
	switch r.recordSize {
	case 24:
		s := off + bit*3
		return int(b[s])<<16 | int(b[s+1])<<8 | int(b[s+2]), nil
	case 28:
		mid := int(b[off+3])
		if bit == 0 {
			return ((mid >> 4) << 24) | int(b[off])<<16 | int(b[off+1])<<8 | int(b[off+2]), nil
		}
		return ((mid & 0x0F) << 24) | int(b[off+4])<<16 | int(b[off+5])<<8 | int(b[off+6]), nil
	case 32:
		s := off + bit*4
		return int(binary.BigEndian.Uint32(b[s : s+4])), nil
	default:
		return 0, errors.New("unsupported record size")
	}
}

func (r *MmdbReader) decode(offset int, base int, depth int) (any, int, error) {
	if depth > 64 {
		return nil, offset, errors.New("mmdb pointer recursion limit exceeded")
	}
	b := r.buf
	if offset < 0 || offset >= len(b) {
		return nil, offset, errors.New("decode offset out of bounds")
	}
	ctrl := b[offset]
	offset++
	dtype := int(ctrl >> 5)

	if dtype == 1 { // pointer
		psize := (ctrl >> 3) & 0x3
		vv := int(ctrl & 0x7)
		var ptr int
		switch psize {
		case 0:
			if offset >= len(b) {
				return nil, offset, errors.New("truncated pointer")
			}
			ptr = (vv << 8) + int(b[offset])
			offset++
		case 1:
			if offset+2 > len(b) {
				return nil, offset, errors.New("truncated pointer")
			}
			ptr = ((vv << 16) | int(binary.BigEndian.Uint16(b[offset:offset+2]))) + 2048
			offset += 2
		case 2:
			if offset+3 > len(b) {
				return nil, offset, errors.New("truncated pointer")
			}
			ptr = ((vv << 24) | int(b[offset])<<16 | int(b[offset+1])<<8 | int(b[offset+2])) + 526336
			offset += 3
		default:
			if offset+4 > len(b) {
				return nil, offset, errors.New("truncated pointer")
			}
			ptr = int(binary.BigEndian.Uint32(b[offset : offset+4]))
			offset += 4
		}
		val, _, err := r.decode(base+ptr, base, depth+1)
		return val, offset, err
	}

	if dtype == 0 {
		if offset >= len(b) {
			return nil, offset, errors.New("truncated extended type")
		}
		dtype = int(b[offset]) + 7
		offset++
	}

	size := int(ctrl & 0x1F)
	switch size {
	case 29:
		if offset >= len(b) {
			return nil, offset, errors.New("truncated size")
		}
		size = 29 + int(b[offset])
		offset++
	case 30:
		if offset+2 > len(b) {
			return nil, offset, errors.New("truncated size")
		}
		size = 285 + int(binary.BigEndian.Uint16(b[offset:offset+2]))
		offset += 2
	case 31:
		if offset+3 > len(b) {
			return nil, offset, errors.New("truncated size")
		}
		size = 65821 + (int(b[offset])<<16 | int(b[offset+1])<<8 | int(b[offset+2]))
		offset += 3
	}

	switch dtype {
	case 2: // utf8 string
		if offset+size > len(b) {
			return nil, offset, errors.New("truncated string")
		}
		return string(b[offset : offset+size]), offset + size, nil
	case 3: // double
		if offset+8 > len(b) {
			return nil, offset, errors.New("truncated double")
		}
		bits := binary.BigEndian.Uint64(b[offset : offset+8])
		return math.Float64frombits(bits), offset + 8, nil
	case 4: // bytes
		if offset+size > len(b) {
			return nil, offset, errors.New("truncated bytes")
		}
		out := make([]byte, size)
		copy(out, b[offset:offset+size])
		return out, offset + size, nil
	case 5, 6, 9, 10: // uint16/32/64/128
		if offset+size > len(b) {
			return nil, offset, errors.New("truncated uint")
		}
		var v uint64
		for _, by := range b[offset : offset+size] {
			v = (v << 8) | uint64(by)
		}
		return v, offset + size, nil
	case 7: // map
		if size > len(b)-offset {
			return nil, offset, errors.New("truncated map")
		}
		capHint := size
		if capHint > 1024 {
			capHint = 1024
		}
		m := make(map[string]any, capHint)
		for i := 0; i < size; i++ {
			k, nextOff, err := r.decode(offset, base, depth+1)
			if err != nil {
				return nil, nextOff, err
			}
			v, nextOff2, err := r.decode(nextOff, base, depth+1)
			if err != nil {
				return nil, nextOff2, err
			}
			ks, _ := k.(string)
			m[ks] = v
			offset = nextOff2
		}
		return m, offset, nil
	case 8: // int32
		if offset+size > len(b) {
			return nil, offset, errors.New("truncated int32")
		}
		var v int32
		for _, by := range b[offset : offset+size] {
			v = (v << 8) | int32(by)
		}
		return v, offset + size, nil
	case 11: // array
		if size > len(b)-offset {
			return nil, offset, errors.New("truncated array")
		}
		capHint := size
		if capHint > 1024 {
			capHint = 1024
		}
		arr := make([]any, 0, capHint)
		for i := 0; i < size; i++ {
			v, nextOff, err := r.decode(offset, base, depth+1)
			if err != nil {
				return nil, nextOff, err
			}
			arr = append(arr, v)
			offset = nextOff
		}
		return arr, offset, nil
	case 14: // bool
		return size != 0, offset, nil
	case 15: // float
		if offset+4 > len(b) {
			return nil, offset, errors.New("truncated float")
		}
		bits := binary.BigEndian.Uint32(b[offset : offset+4])
		return math.Float32frombits(bits), offset + 4, nil
	default:
		return nil, offset + size, nil
	}
}

// CountryCode 查询 IP 对应的国家/地区 ISO 代码（如 CN / HK / JP / US）。
func (r *MmdbReader) CountryCode(ipStr string) string {
	if r == nil {
		return ""
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(ipStr))
	if err != nil {
		return ""
	}
	addr = addr.Unmap()
	if addr.Is6() && r.ipVersion == 4 {
		return ""
	}

	node := 0
	if addr.Is4() && r.ipVersion == 6 {
		node = r.ipv4Start
	}
	raw := addr.AsSlice()
	for _, by := range raw {
		for shift := 7; shift >= 0; shift-- {
			if node >= r.nodeCount {
				break
			}
			next, err := r.readRecord(node, int((by>>shift)&1))
			if err != nil {
				return ""
			}
			node = next
		}
		if node >= r.nodeCount {
			break
		}
	}
	if node <= r.nodeCount {
		return ""
	}
	ptr := (node - r.nodeCount) + r.treeSize
	val, _, err := r.decode(ptr, r.dataBase, 0)
	if err != nil {
		return ""
	}
	rec, ok := val.(map[string]any)
	if !ok {
		return ""
	}
	if c, ok := rec["country"].(map[string]any); ok {
		if code, ok := c["iso_code"].(string); ok && strings.TrimSpace(code) != "" {
			return strings.ToUpper(strings.TrimSpace(code))
		}
	}
	if rc, ok := rec["registered_country"].(map[string]any); ok {
		if code, ok := rc["iso_code"].(string); ok && strings.TrimSpace(code) != "" {
			return strings.ToUpper(strings.TrimSpace(code))
		}
	}
	return ""
}
