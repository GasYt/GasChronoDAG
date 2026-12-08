// Package kvcache 实现纯 Go、零外部依赖、WASM 兼容的大模型 KV-Cache 前缀树仿真与字节级击穿剖析引擎。
// 支持 Anthropic、OpenAI、Gemini 与 vLLM (PagedAttention) 四种主流推理后端缓存策略。
package kvcache

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/chronodag/chronodag/pkg/schema"
)

// Token 表示经确定性子词分词器切分后的单个词元及其精确字节区间。
type Token struct {
	ID        uint32 `json:"id"`
	Text      string `json:"text"`
	ByteStart int    `json:"byteStart"`
	ByteEnd   int    `json:"byteEnd"`
}

// PromptSegment 记录序列化 Prompt 中各个逻辑分区（system / tools / messages[i]）的字节与词元边界。
type PromptSegment struct {
	Section    string `json:"section"`
	ByteStart  int    `json:"byteStart"`
	ByteEnd    int    `json:"byteEnd"`
	TokenStart int    `json:"tokenStart"`
	TokenEnd   int    `json:"tokenEnd"`
}

// SectionTokens 汇总单步上下文中三大分区的 Token 占比，供前端瀑布图可视化。
type SectionTokens struct {
	SystemTokens  int `json:"systemTokens"`
	ToolTokens    int `json:"toolTokens"`
	HistoryTokens int `json:"historyTokens"`
}

// SerializedPrompt 保存单步 LLMSnapshot 经规范化线格式编码后的原始字节流、词元序列及分区索引。
type SerializedPrompt struct {
	RawText   string          `json:"rawText"`
	Tokens    []Token         `json:"tokens"`
	Segments  []PromptSegment `json:"segments"`
	Breakdown SectionTokens   `json:"breakdown"`
}

// SectionAtToken 根据词元下标定位其所属的逻辑分区（如 "system"、"tools"、"messages[2]"）。
func (p *SerializedPrompt) SectionAtToken(tokenIdx int) string {
	if p == nil || len(p.Segments) == 0 {
		return "unknown"
	}
	if tokenIdx < 0 {
		return p.Segments[0].Section
	}
	for _, seg := range p.Segments {
		if tokenIdx >= seg.TokenStart && tokenIdx < seg.TokenEnd {
			return seg.Section
		}
	}
	return p.Segments[len(p.Segments)-1].Section
}

// SectionAtByte 根据字节偏移定位其所属的逻辑分区。
func (p *SerializedPrompt) SectionAtByte(byteOffset int) string {
	if p == nil || len(p.Segments) == 0 {
		return "unknown"
	}
	for _, seg := range p.Segments {
		if byteOffset >= seg.ByteStart && byteOffset < seg.ByteEnd {
			return seg.Section
		}
	}
	return p.Segments[len(p.Segments)-1].Section
}

// 常见英文与代码高频后缀，用于在长标识符中进行符合 BPE 统计规律的子词切分。
var commonBPESuffixes = []string{
	"ation", "ition", "ment", "ness", "able", "ible",
	"ting", "ring", "ling", "ing", "tion", "sion",
	"Error", "Token", "Cache", "Node", "Tree", "File", "Path",
}

// Tokenize 执行零外部依赖的高速确定性子词切分（对标 cl100k_base 粒度）。
// 保证所有生成 Token 的 [ByteStart, ByteEnd) 严格连续无缝覆盖 [0, len(text))。
func Tokenize(text string) []Token {
	n := len(text)
	if n == 0 {
		return nil
	}
	// 预分配容量以消除热路径切片扩容开销（平均约 3.8 字节/词元）。
	tokens := make([]Token, 0, n/3+8)
	i := 0

	for i < n {
		b := text[i]

		// 1. 换行符单独或成对成词元
		if b == '\r' || b == '\n' {
			start := i
			if b == '\r' && i+1 < n && text[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
			tokens = appendToken(tokens, text, start, i)
			continue
		}

		// 2. 水平空白处理：模拟 BPE 的前导单空格粘连词首机制，多空格缩进合并为缩进词元
		if b == ' ' || b == '\t' {
			start := i
			for i < n && (text[i] == ' ' || text[i] == '\t') && (i-start) < 16 {
				i++
			}
			wsLen := i - start
			// 若仅单个空格且紧跟 ASCII 字母，则与后续单词粘连（如 " hello"）
			if wsLen == 1 && b == ' ' && i < n && isASCIILetter(text[i]) {
				wordEnd := scanASCIIWord(text, i)
				tokens = appendSubwords(tokens, text, start, wordEnd)
				i = wordEnd
				continue
			}
			tokens = appendToken(tokens, text, start, i)
			continue
		}

		// 3. ASCII 字母开头的单词或驼峰标识符
		if isASCIILetter(b) {
			wordEnd := scanASCIIWord(text, i)
			tokens = appendSubwords(tokens, text, i, wordEnd)
			i = wordEnd
			continue
		}

		// 4. 数字序列：按 cl100k_base 规律每 1~3 位数字切分为一个词元
		if isASCIIDigit(b) {
			start := i
			for i < n && isASCIIDigit(text[i]) && (i-start) < 3 {
				i++
			}
			tokens = appendToken(tokens, text, start, i)
			continue
		}

		// 5. ASCII 标点与运算符：合并常见双字符符号，其余单字节切分
		if b < utf8.RuneSelf {
			start := i
			i++
			if i < n && isPairedPunct(b, text[i]) {
				i++
			}
			tokens = appendToken(tokens, text, start, i)
			continue
		}

		// 6. 多字节 UTF-8 字符（中日韩字符及特殊符号）：单字符或按 3 字节粒度切分
		_, width := utf8.DecodeRuneInString(text[i:])
		if width <= 0 {
			width = 1
		}
		tokens = appendToken(tokens, text, i, i+width)
		i += width
	}

	return tokens
}

// CountTokens 快速统计给定文本的确定性子词 Token 数。
func CountTokens(text string) int {
	return len(Tokenize(text))
}

// appendToken 构造带 FNV-1a 32 位哈希 ID 的 Token 并追加至切片。
func appendToken(dst []Token, full string, start, end int) []Token {
	if start >= end {
		return dst
	}
	sub := full[start:end]
	return append(dst, Token{
		ID:        hashTokenString(sub),
		Text:      sub,
		ByteStart: start,
		ByteEnd:   end,
	})
}

// appendSubwords 将较长的英文单词或代码标识符按驼峰边界与 BPE 子词粒度切分为确定性词元。
func appendSubwords(dst []Token, full string, start, end int) []Token {
	length := end - start
	// 短词（含可选前导空格 <= 6 字节）直接作为单一词元
	if length <= 6 {
		return appendToken(dst, full, start, end)
	}

	// 检查驼峰边界（如 DivergedByteOffset -> Diverged | Byte | Offset）
	wordStart := start
	if full[wordStart] == ' ' {
		wordStart++
	}
	cur := start
	for idx := wordStart + 1; idx < end; idx++ {
		prev := full[idx-1]
		ch := full[idx]
		if isASCIILower(prev) && isASCIIUpper(ch) && idx-cur >= 2 {
			dst = appendChunkedStem(dst, full, cur, idx)
			cur = idx
		}
	}
	if cur < end {
		dst = appendChunkedStem(dst, full, cur, end)
	}
	return dst
}

// appendChunkedStem 对单一词干做后缀剥离与固定 4~5 字节确定性子词切分。
func appendChunkedStem(dst []Token, full string, start, end int) []Token {
	length := end - start
	if length <= 6 {
		return appendToken(dst, full, start, end)
	}

	sub := full[start:end]
	for _, suf := range commonBPESuffixes {
		if len(sub) > len(suf)+2 && strings.HasSuffix(sub, suf) {
			stemEnd := end - len(suf)
			dst = appendFixedChunks(dst, full, start, stemEnd, 5)
			return appendToken(dst, full, stemEnd, end)
		}
	}
	return appendFixedChunks(dst, full, start, end, 5)
}

func appendFixedChunks(dst []Token, full string, start, end, step int) []Token {
	for p := start; p < end; p += step {
		q := p + step
		if q > end {
			q = end
		}
		// 避免末尾留下仅 1 字节的孤立碎片
		if end-q == 1 {
			q = end
		}
		dst = appendToken(dst, full, p, q)
		if q == end {
			break
		}
	}
	return dst
}

func scanASCIIWord(s string, pos int) int {
	n := len(s)
	for pos < n && isASCIILetter(s[pos]) {
		pos++
	}
	return pos
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIILower(b byte) bool {
	return b >= 'a' && b <= 'z'
}

func isASCIIUpper(b byte) bool {
	return b >= 'A' && b <= 'Z'
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isPairedPunct(a, b byte) bool {
	switch a {
	case '=', '!', '<', '>':
		return b == '='
	case '-':
		return b == '>' || b == '-'
	case ':':
		return b == ':'
	case '/', '*':
		return b == '/' || b == '*'
	}
	return false
}

func hashTokenString(s string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	id := h.Sum32()
	if id == 0 {
		return 1
	}
	return id
}

// HashTokenBlock 计算一个固定块内所有词元 ID 与精确文本的 64 位确定性内容指纹。
func HashTokenBlock(tokens []Token) uint64 {
	h := fnv.New64a()
	var buf [4]byte
	for _, tok := range tokens {
		buf[0] = byte(tok.ID >> 24)
		buf[1] = byte(tok.ID >> 16)
		buf[2] = byte(tok.ID >> 8)
		buf[3] = byte(tok.ID)
		_, _ = h.Write(buf[:])
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(tok.Text))
		_, _ = h.Write([]byte{0xff})
	}
	return h.Sum64()
}

// SerializeSnapshot 将单步 LLMSnapshot 严格按推理引擎真实前缀拼接顺序编码为字节流并完成分词。
// 注意：保持 Tools 切片原始顺序以忠实捕获 MCP 工具注册乱序引发的 KV 击穿。
func SerializeSnapshot(snap *schema.LLMSnapshot) *SerializedPrompt {
	if snap == nil {
		return &SerializedPrompt{}
	}

	var sb strings.Builder
	type rawSeg struct {
		section   string
		byteStart int
		byteEnd   int
	}
	rawSegs := make([]rawSeg, 0, 2+len(snap.Messages))

	// 1. System Prompt 分区
	sysStart := sb.Len()
	sb.WriteString("<|system|>\n")
	sb.WriteString(snap.SystemPrompt)
	sb.WriteString("\n")
	sysEnd := sb.Len()
	rawSegs = append(rawSegs, rawSeg{section: "system", byteStart: sysStart, byteEnd: sysEnd})

	// 2. Tools Schema 分区（严格保留 snap.Tools 切片顺序）
	toolsStart := sb.Len()
	sb.WriteString("<|tools|>\n")
	for _, tool := range snap.Tools {
		sb.WriteString("{\"name\":")
		nameJSON, _ := json.Marshal(tool.Name)
		sb.Write(nameJSON)
		if tool.Description != "" {
			sb.WriteString(",\"description\":")
			descJSON, _ := json.Marshal(tool.Description)
			sb.Write(descJSON)
		}
		if len(tool.Schema) > 0 {
			sb.WriteString(",\"parameters\":")
			sb.WriteString(marshalCanonicalMap(tool.Schema))
		}
		sb.WriteString("}\n")
	}
	toolsEnd := sb.Len()
	rawSegs = append(rawSegs, rawSeg{section: "tools", byteStart: toolsStart, byteEnd: toolsEnd})

	// 3. Messages 对话历史分区
	for idx, msg := range snap.Messages {
		mStart := sb.Len()
		sb.WriteString("<|msg role=")
		sb.WriteString(msg.Role)
		if msg.ToolName != "" {
			sb.WriteString(" tool=")
			sb.WriteString(msg.ToolName)
		}
		if msg.ToolCallID != "" {
			sb.WriteString(" call_id=")
			sb.WriteString(msg.ToolCallID)
		}
		sb.WriteString("|>\n")
		sb.WriteString(msg.Content)
		sb.WriteString("\n")
		mEnd := sb.Len()
		rawSegs = append(rawSegs, rawSeg{
			section:   fmt.Sprintf("messages[%d]", idx),
			byteStart: mStart,
			byteEnd:   mEnd,
		})
	}

	rawText := sb.String()
	tokens := Tokenize(rawText)

	// 将字节级分区边界映射至精确的 Token 索引区间
	segments := make([]PromptSegment, len(rawSegs))
	var breakdown SectionTokens
	tokCursor := 0
	totalToks := len(tokens)

	for sIdx, rs := range rawSegs {
		for tokCursor < totalToks && tokens[tokCursor].ByteEnd <= rs.byteStart {
			tokCursor++
		}
		tStart := tokCursor
		tEnd := tStart
		for tEnd < totalToks && tokens[tEnd].ByteStart < rs.byteEnd {
			tEnd++
		}
		tokCursor = tEnd

		segments[sIdx] = PromptSegment{
			Section:    rs.section,
			ByteStart:  rs.byteStart,
			ByteEnd:    rs.byteEnd,
			TokenStart: tStart,
			TokenEnd:   tEnd,
		}
		count := tEnd - tStart
		switch {
		case rs.section == "system":
			breakdown.SystemTokens += count
		case rs.section == "tools":
			breakdown.ToolTokens += count
		default:
			breakdown.HistoryTokens += count
		}
	}

	return &SerializedPrompt{
		RawText:   rawText,
		Tokens:    tokens,
		Segments:  segments,
		Breakdown: breakdown,
	}
}

// marshalCanonicalMap 递归按字典序序列化任意 JSON Map 结构，保证跨平台字节级确定性。
func marshalCanonicalMap(v any) string {
	switch val := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			kb, _ := json.Marshal(k)
			b.Write(kb)
			b.WriteByte(':')
			b.WriteString(marshalCanonicalMap(val[k]))
		}
		b.WriteByte('}')
		return b.String()
	case []any:
		var b strings.Builder
		b.WriteByte('[')
		for i, item := range val {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(marshalCanonicalMap(item))
		}
		b.WriteByte(']')
		return b.String()
	default:
		raw, err := json.Marshal(val)
		if err != nil {
			return "null"
		}
		return string(raw)
	}
}

// ExtractUTF8Snippet 在给定字节偏移附近提取安全的单行可读预览片段，避免截断 UTF-8 字符。
func ExtractUTF8Snippet(text string, byteOffset int, windowBytes int) string {
	if len(text) == 0 {
		return ""
	}
	if windowBytes <= 0 {
		windowBytes = 72
	}
	if byteOffset < 0 {
		byteOffset = 0
	}
	if byteOffset > len(text) {
		byteOffset = len(text)
	}

	start := byteOffset - 36
	if start < 0 {
		start = 0
	}
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}

	end := start + windowBytes
	if end > len(text) {
		end = len(text)
	}
	for end > start && end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}

	snippet := text[start:end]
	snippet = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, snippet)
	return strings.TrimSpace(snippet)
}
