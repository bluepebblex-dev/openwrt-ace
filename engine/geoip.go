// geoip.go: 只读 GeoIP 查询子命令。
//
// 从 MaxMind DB（MMDB）读取 IP → 国家/地区码。纯 Go、不联网、不改路由：
// stdin 每行一个 IP，stdout 每行 "ip\tcc"（cc 为两位国家码，查不到则留空）。
// 用于链路地球的「点亮国家」统计；数据库是 mihomo 自带的 geoip.metadb
// （Meta-geoip0，值为字符串或字符串数组，无国家码的条目如 "cloudflare"
// 不算国家，输出空）。
//
// 文件布局（规范 2.0 / 3.0）：
//
//	[ 搜索树 | 16 字节分隔 | 数据段 | (元数据) | 标记+元数据 ]
//
// 标记 "\xab\xcd\xefMaxMind.com" 的起点 = 数据段结束。元数据 map 要么直接
// 紧跟标记（本项目的 geoip.metadb 就是这种），要么在标准尾指针块之后。
//
// 偏移基准（关键，容易错）：
//
//	终止记录 v > nodeCount → 数据段绝对偏移 = v − nodeCount + 搜索树大小 + 16
//	数据段指针（type 1）   → 绝对偏移 = 值 + 搜索树大小 + 16
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"sort"
	"strings"
)

const mmdbMetaMarker = "\xab\xcd\xefMaxMind.com"

// 搜索树与数据段之间固定 16 字节分隔（标准布局；本项目的 geoip.metadb 里
// 这 16 字节是零，属于数据段前的合法分隔）。数据段起点 = searchTree + 16，
// 也是终止记录 / 数据段指针 → 绝对偏移的基准。
//
// 已对照官方 oschwald/maxminddb-golang v1.12.0：
//
//	dataSectionStart := searchTreeSize + 16
//	abs := dataSectionStart + (pointer − NodeCount)
const mmdbDataSeparator = 16

type mmdbReader struct {
	file        []byte
	nodeCount   uint32
	recordSize  uint16
	ipVersion   uint16
	searchTree  uint32 // 搜索树大小 = nodeCount * recordSize / 4
	dataStart   uint32 // 数据段起点 = searchTree + 16
	dataEnd     uint32 // 数据段结束 = 标记起点
	// 两个不同的基准（极易混淆，已对官方 oschwald/maxminddb-golang 逐行确认）：
	//
	//	终止记录 v > nodeCount → 绝对偏移 = v − nodeCount + searchTree
	//	    （官方 resolveDataPointer 的 +16 与 −16 抵消）
	//	数据段内部指针（type 1）→ 绝对偏移 = 值 + searchTree + 16
	//	    （官方 decoder 在 buffer[dataSectionStart:dataSectionEnd] 上解码，
	//	      指针相对数据段起点，即 searchTree + 16）
	//
	// dataPtrBase 是第二个基准。
	dataPtrBase uint32
	// ipv4Start 是 v6 树中 v4 地址的起始节点（前 96 个 0 位走出来的位置），
	// v4 查找从它开始只走 32 位。
	ipv4Start uint32
}

func mmdbOpen(path string) (*mmdbReader, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 %s: %w", path, err)
	}
	markIdx := bytes.LastIndex(b, []byte(mmdbMetaMarker))
	if markIdx < 0 || markIdx+len(mmdbMetaMarker) > len(b) {
		return nil, fmt.Errorf("%s: 不是有效的 MaxMind DB（缺元数据标记）", path)
	}
	// 元数据 map：优先按「直接紧跟标记」解码；失败再按标准尾指针块（标记后
	// 16 字节的指针指回控制字节）解码。
	var mp map[string]any
	if meta := b[markIdx+len(mmdbMetaMarker):]; len(meta) > 0 && meta[0]>>5 == 7 {
		// 元数据段起点 = 标记后（指针相对此起点）。
		metaStart := markIdx + len(mmdbMetaMarker)
		if val, _, err := mmdbDecode(b, metaStart, metaStart); err == nil {
			if m, ok := val.(map[string]any); ok {
				mp = m
			}
		}
	}
	if mp == nil && markIdx+len(mmdbMetaMarker)+16 <= len(b) {
		// 标准布局：标记后 16 字节内，末 4 字节是大端 uint32 指针，
		// 相对「元数据段起点」（= 标记后 16 字节处）。
		metaStart := markIdx + len(mmdbMetaMarker) + 16
		ptrVal := binary.BigEndian.Uint32(b[markIdx+len(mmdbMetaMarker)+12 : markIdx+len(mmdbMetaMarker)+16])
		ctrlPos := metaStart - int(ptrVal)
		if ctrlPos >= 0 && ctrlPos < len(b) {
			if val, _, err := mmdbDecode(b, ctrlPos, metaStart); err == nil {
				if m, ok := val.(map[string]any); ok {
					mp = m
				}
			}
		}
	}
	if mp == nil {
		return nil, fmt.Errorf("%s: 元数据解析失败", path)
	}
	nodeCount, _ := mp["node_count"].(uint32)
	recordSize, _ := mp["record_size"].(uint16)
	ipVersion, _ := mp["ip_version"].(uint16)
	if nodeCount == 0 || recordSize < 16 || recordSize > 28 {
		return nil, fmt.Errorf("%s: 元数据异常 nodeCount=%d recordSize=%d", path, nodeCount, recordSize)
	}
	if ipVersion != 4 && ipVersion != 6 {
		return nil, fmt.Errorf("%s: 不支持的 ip_version=%d", path, ipVersion)
	}
	searchTree := nodeCount * uint32(recordSize) / 4
	dataStart := searchTree + mmdbDataSeparator
	dataEnd := uint32(markIdx)
	if dataStart > dataEnd {
		return nil, fmt.Errorf("%s: 搜索树超出数据段（tree=%d end=%d）", path, searchTree, dataEnd)
	}
	r := &mmdbReader{
		file:        b,
		nodeCount:   nodeCount,
		recordSize:  recordSize,
		ipVersion:   ipVersion,
		searchTree:  searchTree,
		dataStart:   dataStart,
		dataEnd:     dataEnd,
		dataPtrBase: dataStart,
	}
	// v6 树里 v4 地址的起始节点：从根走 96 个 0 位（0::/96 前缀）。
	if ipVersion == 6 {
		r.ipv4Start = r.v4StartNode()
	}
	return r, nil
}

// v4StartNode 从根走 96 个 0 位得到 v4 查找的起始节点。
func (r *mmdbReader) v4StartNode() uint32 {
	var node uint32
	for i := 0; i < 96; i++ {
		rec := r.readNodeRec(node, 0)
		if rec < r.nodeCount {
			node = rec
		} else {
			break // 空记录或数据指针：不再深入
		}
	}
	return node
}

// ---------------------------------------------------------------------------
// 搜索树遍历
// ---------------------------------------------------------------------------

// lookup 返回该 IP 命中的数据段绝对文件偏移，-1 表示无记录。
//
// 参考 maxmind/MaxMind-DB 官方 reader（格式 2.0）：状态是「节点编号」，
// 每读一位：
//
//	记录 < nodeCount        → 下一个节点编号，继续
//	记录 == nodeCount       → 空记录，终止（无数据）
//	记录 > nodeCount        → 数据指针，终止；绝对偏移 =
//	                          (记录 − nodeCount) + 搜索树大小
//
// 注意：这里基准是 searchTree（不是 dataStart）。官方 reader 里
// dataSectionStart = searchTree+16，但 resolveDataPointer 又减回
// −16，两者抵消 → 终止记录绝对偏移 = searchTree + (记录 − nodeCount)。
// 文件开头那 16 字节零是数据段内的 padding（偏移 0..15 无值），
// 数据段内部指针（type 1）的基准才是 dataStart = searchTree+16。
//
// v4 地址在 v6 树里落在 0::/96 前缀下，从 ipv4Start（根走 96 个 0 位）开始，
// 只走后 32 位。
func (r *mmdbReader) lookup(ip netip.Addr) int {
	isV4 := ip.Is4()
	var b4 [4]byte
	var b16 [16]byte
	var node uint32
	bitCount := 128
	byteBase := 0
	if r.ipVersion == 4 {
		if !isV4 {
			return -1
		}
		a := ip.As4()
		b4 = a
		bitCount = 32
	} else if isV4 {
		a := ip.As4()
		copy(b16[12:], a[:])
		node = r.ipv4Start
		byteBase = 12
	} else {
		b16 = ip.As16()
	}
	for i := 0; i < bitCount && node < r.nodeCount; i++ {
		var bit int
		if r.ipVersion == 4 {
			bit = int(b4[i/8]>>(7-i%8) & 1)
		} else {
			bit = int(b16[byteBase+i/8]>>(7-i%8) & 1)
		}
		node = r.readNodeRec(node, bit)
	}
	if node <= r.nodeCount {
		return -1 // 空记录或越界
	}
	// 终止记录 → 绝对偏移 = (记录 − nodeCount) + 搜索树大小。
	// 官方 resolveDataPointer 里 dataSectionSeparatorSize(+16) 与
	// −dataSectionSeparatorSize(−16) 抵消，所以这里是 searchTree 而不是 dataStart。
	abs := node - r.nodeCount + r.searchTree
	if abs < r.searchTree || abs >= r.dataEnd {
		return -1
	}
	return int(abs)
}

// readNodeRec 读节点编号 node 的第 index（0/1）个记录，返回原始记录值。
func (r *mmdbReader) readNodeRec(node uint32, index int) uint32 {
	recSize := uint32(r.recordSize)
	base := node * recSize / 4
	switch recSize {
	case 24:
		o := base + uint32(index)*3
		return uint32(r.file[o])<<16 | uint32(r.file[o+1])<<8 | uint32(r.file[o+2])
	case 28:
		o := base + uint32(index)*3
		// 中间字节共享：左记录取高 4 位，右记录取低 4 位。
		prefix := r.file[base+3]
		if index == 0 {
			return uint32(r.file[o])<<16 | uint32(r.file[o+1])<<8 | (uint32(prefix) >> 4)
		}
		return uint32(r.file[o])<<16 | uint32(r.file[o+1])<<8 | (uint32(prefix) & 0x0F)
	case 16, 20, 32:
		return r.readBits(base, uint16(index)*r.recordSize, r.recordSize)
	}
	return 0
}

// readBits 从 base 字节偏移、bitOffset 位起读 n 位（big-endian）。
func (r *mmdbReader) readBits(base uint32, bitOffset, n uint16) uint32 {
	var v uint32
	for i := uint16(0); i < n; i++ {
		pos := int(base) + int(bitOffset+i)/8
		bit := (r.file[pos] >> (7 - int(bitOffset+i)%8)) & 1
		v = v<<1 | uint32(bit)
	}
	return v
}

// ---------------------------------------------------------------------------
// 数据段解码（只实现国家码提取需要的类型子集）
// ---------------------------------------------------------------------------

// valueAt 解码数据段偏移处的值，提取「两位小写字母」国家码；无则空串。
func (r *mmdbReader) valueAt(abs uint32) string {
	if abs >= r.dataEnd {
		return ""
	}
	v, _ := r.decodeAnyAt(abs)
	return countryFromValue(v)
}

// mmdbDecode 是元数据解码用的通用单值解码器。ptrBase 是指针的基准偏移
// （元数据指针相对元数据段起点，故传入元数据控制字节的绝对偏移）。返回
// (值, 新偏移)，err 为 nil 时 newOff 仅在非指针分支有意义。
func mmdbDecode(b []byte, off int, ptrBase int) (any, int, error) {
	if off >= len(b) {
		return nil, off, fmt.Errorf("偏移越界 %d/%d", off, len(b))
	}
	ctrl := b[off]
	off++
	typ := int(ctrl >> 5)
	if typ == 0 { // 扩展类型：下一字节 = 类型 − 7
		if off >= len(b) {
			return nil, off, fmt.Errorf("扩展类型越界")
		}
		typ = int(b[off]) + 7
		off++
	}
	size, off, err := mmdbSizeBytes(ctrl, b, off, typ != 1)
	if err != nil {
		return nil, off, err
	}
	switch typ {
	case 1: // 指针（相对元数据段起点）
		abs, o2 := mmdbPointer(ctrl, size, b, off)
		val, _, derr := mmdbDecode(b, int(abs)+ptrBase, ptrBase)
		return val, o2, derr
	case 2: // utf8 string
		if off+size > len(b) {
			return nil, off, fmt.Errorf("字符串越界")
		}
		return string(b[off : off+size]), off + size, nil
	case 5: // uint16
		v := uint16(0)
		for i := 0; i < size; i++ {
			v = v<<8 | uint16(b[off+i])
		}
		return v, off + size, nil
	case 6: // uint32
		v := uint32(0)
		for i := 0; i < size; i++ {
			v = v<<8 | uint32(b[off+i])
		}
		return v, off + size, nil
	case 9: // uint64
		v := uint64(0)
		for i := 0; i < size; i++ {
			v = v<<8 | uint64(b[off+i])
		}
		return v, off + size, nil
	case 7: // map
		out := make(map[string]any, size)
		for i := 0; i < size; i++ {
			k, o1, err := mmdbDecode(b, off, ptrBase)
			if err != nil {
				return nil, o1, err
			}
			v, o2, err := mmdbDecode(b, o1, ptrBase)
			if err != nil {
				return nil, o2, err
			}
			if ks, ok := k.(string); ok {
				out[ks] = v
			}
			off = o2
		}
		return out, off, nil
	case 11: // array
		out := make([]any, size)
		for i := 0; i < size; i++ {
			v, o2, err := mmdbDecode(b, off, ptrBase)
			if err != nil {
				return nil, o2, err
			}
			out[i] = v
			off = o2
		}
		return out, off, nil
	case 14: // boolean
		return size != 0, off, nil
	default:
		return nil, off + size, nil
	}
}

// mmdbSizeBytes 解码控制字节的 size 字段，返回 (size, 载荷起点)。
// isPointer 时 size 位不是长度（指针大小在低 3 位 + 高 2 位），原样返回。
func mmdbSizeBytes(ctrl byte, b []byte, off int, isPointer bool) (int, int, error) {
	s := int(ctrl & 0x1F)
	if isPointer {
		return s, off, nil
	}
	switch s {
	case 29:
		if off >= len(b) {
			return 0, off, fmt.Errorf("size 截断")
		}
		return int(b[off]) + 28, off + 1, nil
	case 30:
		if off+2 > len(b) {
			return 0, off, fmt.Errorf("size 截断")
		}
		return int(b[off])<<8 | int(b[off+1]) + 285, off + 2, nil
	case 31:
		if off+4 > len(b) {
			return 0, off, fmt.Errorf("size 截断")
		}
		return int(b[off])<<24 | int(b[off+1])<<16 | int(b[off+2])<<8 | int(b[off+3]) + 69837, off + 4, nil
	default:
		return s, off, nil
	}
}

// mmdbPointer 按控制字节的低 5 位（size 域）解码指针值，返回绝对偏移（相对
// 缓冲区起点）。参考 maxminddb 官方 decoder：指针大小 = (size&0x7)+1... 注意
// 规范里指针大小 = (size 域 >> 3) + 1，低 3 位是高位。
func mmdbPointer(ctrl byte, sizeDomain int, b []byte, off int) (uint32, int) {
	psize := (sizeDomain>>3)+1
	var pv uint32
	switch psize {
	case 1:
		pv = uint32(sizeDomain&7)<<8 | uint32(b[off])
		off += 1
	case 2:
		pv = 2048 + uint32(sizeDomain&7)<<16 | uint32(b[off])<<8 | uint32(b[off+1])
		off += 2
	case 3:
		pv = 2048 + 526336 + uint32(sizeDomain&7)<<24 | uint32(b[off])<<16 | uint32(b[off+1])<<8 | uint32(b[off+2])
		off += 3
	default:
		pv = binary.BigEndian.Uint32(b[off : off+4])
		off += 4
	}
	return pv, off
}

// decodeAnyAt 在数据段 off（绝对文件偏移）处解码一个值。指针相对数据段起点
// （基准 dataPtrBase）。depth 限制指针链深度（Meta-geoip0 正常 ≤2 层），
// 防止损坏数据形成指针环。
func (r *mmdbReader) decodeAnyAt(off uint32) (any, uint32) {
	return r.decodeDepth(off, 8)
}

func (r *mmdbReader) decodeDepth(off, depth uint32) (any, uint32) {
	if off >= r.dataEnd {
		return nil, off
	}
	ctrl := r.file[off]
	off++
	typ := int(ctrl >> 5)
	if typ == 0 {
		if off >= r.dataEnd {
			return nil, off
		}
		typ = int(r.file[off]) + 7
		off++
	}
	size := int(ctrl & 0x1F)
	if typ != 1 {
		switch {
		case size == 29:
			if off >= r.dataEnd {
				return nil, off
			}
			size = int(r.file[off]) + 28
			off++
		case size == 30:
			if off+2 > r.dataEnd {
				return nil, off
			}
			size = int(r.file[off])<<8 | int(r.file[off+1]) + 285
			off += 2
		case size == 31:
			if off+4 > r.dataEnd {
				return nil, off
			}
			size = int(r.file[off])<<24 | int(r.file[off+1])<<16 | int(r.file[off+2])<<8 | int(r.file[off+3]) + 69837
			off += 4
		}
	}
	if size < 0 || size > 1<<20 {
		return nil, off
	}
	switch typ {
	case 1: // 指针（相对数据段起点）
		if depth == 0 {
			return nil, off
		}
		// 指针大小 = (size 域 >> 3) + 1 字节；值 = (size 域低 3 位) * 256^(大小-1) + 后续字节。
		// 注意优先级：必须写成 ((ctrl>>3)&3)+1，裸写 &3+1 会变成 &4。
		psize := ((ctrl>>3)&3) + 1
		var pv uint32
		switch psize {
		case 1:
			if off >= r.dataEnd {
				return nil, off
			}
			pv = uint32(ctrl&7)<<8 | uint32(r.file[off])
			off += 1
		case 2:
			if off+2 > r.dataEnd {
				return nil, off
			}
			pv = 2048 + uint32(ctrl&7)<<16 | uint32(r.file[off])<<8 | uint32(r.file[off+1])
			off += 2
		case 3:
			if off+3 > r.dataEnd {
				return nil, off
			}
			pv = 2048 + 526336 + uint32(ctrl&7)<<24 | uint32(r.file[off])<<16 | uint32(r.file[off+1])<<8 | uint32(r.file[off+2])
			off += 3
		default:
			if off+4 > r.dataEnd {
				return nil, off
			}
			pv = binary.BigEndian.Uint32(r.file[off : off+4])
			off += 4
		}
		target := r.dataPtrBase + pv
		if target >= r.dataEnd {
			return nil, off
		}
		// 跟随指针读目标值，但外层游标停在「指针字节之后」，不是目标值之后。
		// 官方 unmarshalPointer：_, err = d.decode(pointer, ...); return newOffset。
		// 目标值独立存放、可被多个指针共享，外层容器（array/map）的下一个元素
		// 紧跟在本指针字节后面。
		val, _ := r.decodeDepth(target, depth-1)
		return val, off
	case 2: // string
		if off+uint32(size) > r.dataEnd {
			return "", r.dataEnd
		}
		return string(r.file[off : off+uint32(size)]), off + uint32(size)
	case 5: // uint16
		if off+uint32(size) > r.dataEnd {
			return uint16(0), r.dataEnd
		}
		v := uint16(0)
		for i := 0; i < size; i++ {
			v = v<<8 | uint16(r.file[off+uint32(i)])
		}
		return v, off + uint32(size)
	case 6: // uint32
		if off+uint32(size) > r.dataEnd {
			return uint32(0), r.dataEnd
		}
		v := uint32(0)
		for i := 0; i < size; i++ {
			v = v<<8 | uint32(r.file[off+uint32(i)])
		}
		return v, off + uint32(size)
	case 9: // uint64
		if off+uint32(size) > r.dataEnd {
			return uint64(0), r.dataEnd
		}
		v := uint64(0)
		for i := 0; i < size; i++ {
			v = v<<8 | uint64(r.file[off+uint32(i)])
		}
		return v, off + uint32(size)
	case 7: // map
		out := make(map[string]any, size)
		for i := 0; i < size; i++ {
			k, o1 := r.decodeDepth(off, depth)
			v, o2 := r.decodeDepth(o1, depth)
			if ks, ok := k.(string); ok {
				out[ks] = v
			}
			off = o2
		}
		return out, off
	case 11: // array
		out := make([]any, size)
		for i := 0; i < size; i++ {
			v, o2 := r.decodeDepth(off, depth)
			out[i] = v
			off = o2
		}
		return out, off
	case 14: // boolean
		return size != 0, off
	default:
		return nil, off + uint32(size)
	}
}

// countryFromValue 从解码值里挑「两位小写字母」的国家码。
// Meta-geoip0 的值形如 "us"、["cloudflare","us"]、"cn-without-bgp"。
func countryFromValue(v any) string {
	switch t := v.(type) {
	case string:
		return maybeCC(t)
	case []any:
		for _, x := range t {
			if s, ok := x.(string); ok {
				if cc := maybeCC(s); cc != "" {
					return cc
				}
			}
		}
	case map[string]any:
		if sub, ok := t["country"]; ok {
			return countryFromValue(sub)
		}
	}
	return ""
}

func maybeCC(s string) string {
	if len(s) != 2 {
		return ""
	}
	for i := 0; i < 2; i++ {
		c := s[i]
		if c < 'a' || c > 'z' {
			return ""
		}
	}
	return s
}

// ---------------------------------------------------------------------------
// defaultGeoIPPath 按 $WARP_CLIENT_HOME/core → /etc/ace/core → /etc/mihomo 的顺序
// 找本地 geoip.metadb；纯本地、不联网。
func defaultGeoIPPath() string {
	if home := os.Getenv("WARP_CLIENT_HOME"); home != "" {
		c := home + "/core/geoip.metadb"
		if fileExists(c) {
			return c
		}
	}
	for _, p := range []string{"/etc/ace/core/geoip.metadb", "/etc/mihomo/geoip.metadb"} {
		if fileExists(p) {
			return p
		}
	}
	return ""
}

// cnIPv4CIDRs 遍历本地 MMDB 的 IPv4 搜索树，提取所有标记为 CN 的最小 CIDR 覆盖。
// 用途：TUN 接管时把国内公网段排除出 auto-route，让 bypass 模式下国内流量
// 直接走主表 WAN，而不是先被 ip rule 卷进 gVisor TUN 再由规则层放行——
// 隧道未就绪时那几十秒会把 LAN 到国内服务（含管理会话）的 TCP 全掐断。
// MMDB 树本身已压缩相同国家码的相邻前缀，这里再做一次排序合并兜底。
func cnIPv4CIDRs() []string {
	p := defaultGeoIPPath()
	if p == "" {
		return nil
	}
	r, err := mmdbOpen(p)
	if err != nil {
		return nil
	}
	var out []string
	start := uint32(0)
	if r.ipVersion == 6 {
		start = r.ipv4Start
	}
	var walk func(node uint32, prefix uint32, depth int)
	walk = func(node uint32, prefix uint32, depth int) {
		if depth >= 32 || node >= r.nodeCount {
			return
		}
		for bit := 0; bit < 2; bit++ {
			rec := r.readNodeRec(node, bit)
			p2 := prefix | (uint32(bit) << uint(31-depth))
			if rec > r.nodeCount {
				abs := rec - r.nodeCount + r.searchTree
				if abs >= r.searchTree && abs < r.dataEnd && r.valueAt(abs) == "cn" {
					out = append(out, fmt.Sprintf("%d.%d.%d.%d/%d",
						byte(p2>>24), byte(p2>>16), byte(p2>>8), byte(p2), depth+1))
				}
			} else if rec < r.nodeCount {
				walk(rec, p2, depth+1)
			}
		}
	}
	walk(start, 0, 0)
	return sortCIDRStrings(out)
}

// sortCIDRStrings 去重并按数值排序（MMDB 树已压缩相同国家码的相邻前缀）。
func sortCIDRStrings(list []string) []string {
	var pfxs []netip.Prefix
	seen := map[netip.Prefix]bool{}
	for _, s := range list {
		p, err := netip.ParsePrefix(s)
		if err != nil || !p.Addr().Is4() {
			continue
		}
		p = p.Masked()
		if !seen[p] {
			seen[p] = true
			pfxs = append(pfxs, p)
		}
	}
	sort.Slice(pfxs, func(i, j int) bool {
		a, b := uint32(pfxs[i].Addr().As4()[0])<<24|uint32(pfxs[i].Addr().As4()[1])<<16|uint32(pfxs[i].Addr().As4()[2])<<8|uint32(pfxs[i].Addr().As4()[3]),
			uint32(pfxs[j].Addr().As4()[0])<<24|uint32(pfxs[j].Addr().As4()[1])<<16|uint32(pfxs[j].Addr().As4()[2])<<8|uint32(pfxs[j].Addr().As4()[3])
		if a != b {
			return a < b
		}
		return pfxs[i].Bits() < pfxs[j].Bits()
	})
	res := make([]string, 0, len(pfxs))
	for _, p := range pfxs {
		res = append(res, p.String())
	}
	return res
}

// ---------------------------------------------------------------------------
// 子命令入口
// ---------------------------------------------------------------------------

// runGeoIPCmd 实现 `ace-engine geoip`：stdin 每行一个 IP，stdout 出 "ip\tcc"。
// -db 指定 MMDB 路径；缺省按 $WARP_CLIENT_HOME/core/geoip.metadb →
// /etc/ace/core/geoip.metadb 的顺序找（与 mihomo/geo 安装位置一致）。
// 不联网、不改路由；数据库缺失时输出 "geoip\tmissing" 并以 3 退出，
// 调用方（采集器）据此优雅降级。
func runGeoIPCmd(_ context.Context, opts options) error {
	dbPath := opts.dbPath
	if dbPath == "" {
		if home := os.Getenv("WARP_CLIENT_HOME"); home != "" {
			c := home + "/core/geoip.metadb"
			if fileExists(c) {
				dbPath = c
			}
		}
	}
	if dbPath == "" {
		for _, p := range []string{"/etc/ace/core/geoip.metadb", "/etc/mihomo/geoip.metadb"} {
			if fileExists(p) {
				dbPath = p
				break
			}
		}
	}
	if dbPath == "" || !fileExists(dbPath) {
		fmt.Fprintln(os.Stdout, "geoip\tmissing")
		os.Exit(3)
	}
	r, err := mmdbOpen(dbPath)
	if err != nil {
		return err
	}

	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cc := ""
		if ip, err := netip.ParseAddr(line); err == nil {
			off := r.lookup(ip)
			if off >= 0 {
				cc = r.valueAt(uint32(off))
			}
		}
		_, _ = out.WriteString(line)
		_ = out.WriteByte('\t')
		_, _ = out.WriteString(cc)
		_ = out.WriteByte('\n')
	}
	return sc.Err()
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
