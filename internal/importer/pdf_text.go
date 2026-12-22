// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// extractPDFText extracts readable text from a PDF document using only the Go
// standard library. It supports uncompressed and FlateDecode streams,
// ToUnicode CMaps (bfchar/bfrange), and the common text-showing operators.
func extractPDFText(data []byte) (out string, err error) {
	defer func() {
		if r := recover(); r != nil {
			out = ""
			err = fmt.Errorf("pdf parse error: %v", r)
		}
	}()

	trimmed := bytes.TrimLeft(data, " \t\r\n")
	if !bytes.HasPrefix(trimmed, []byte("%PDF-")) {
		return "", errors.New("invalid PDF: missing %PDF- header")
	}

	objects := parsePDFObjects(data)
	if len(objects) == 0 {
		return "", errors.New("invalid PDF: no indirect objects found")
	}

	fontCMaps := collectFontCMaps(objects)
	pages := collectPages(objects, fontCMaps)
	if len(pages) == 0 {
		return "", errors.New("no extractable pages found in PDF")
	}

	// Global font-name fallback for resources inherited from parent nodes.
	globalFonts := map[string]*cmap{}
	for _, p := range pages {
		for name, cm := range p.fonts {
			if _, ok := globalFonts[name]; !ok {
				globalFonts[name] = cm
			}
		}
	}
	for i := range pages {
		for name, cm := range globalFonts {
			if _, ok := pages[i].fonts[name]; !ok {
				pages[i].fonts[name] = cm
			}
		}
	}
	sort.Slice(pages, func(i, j int) bool { return pages[i].num < pages[j].num })

	var builder strings.Builder
	for _, page := range pages {
		if len(page.streams) == 0 {
			continue
		}
		content := bytes.Join(page.streams, []byte("\n"))
		text := extractContentText(content, page.fonts)
		if text == "" {
			continue
		}
		if builder.Len() > 0 && !strings.HasSuffix(builder.String(), "\n") {
			builder.WriteByte('\n')
		}
		builder.WriteString(text)
	}

	result := strings.TrimSpace(builder.String())
	if result == "" {
		return "", errors.New("no extractable text found in PDF")
	}
	return result, nil
}

// --- PDF object model and parsing ---

type pdfName string
type pdfString []byte
type pdfKeyword string

type pdfRef struct {
	num int
}

type pdfObj struct {
	value     any
	stream    []byte
	hasStream bool
}

type pdfPage struct {
	num     int
	streams [][]byte
	fonts   map[string]*cmap
}

var pdfObjHeaderRe = regexp.MustCompile(`(?m)(\d+)\s+(\d+)\s+obj\b`)

func parsePDFObjects(data []byte) map[int]*pdfObj {
	objects := map[int]*pdfObj{}
	cursor := 0
	for cursor < len(data) {
		loc := pdfObjHeaderRe.FindSubmatchIndex(data[cursor:])
		if loc == nil {
			break
		}
		num, convErr := strconv.Atoi(string(data[cursor+loc[2] : cursor+loc[3]]))
		if convErr != nil {
			cursor += loc[1]
			continue
		}
		bodyStart := cursor + loc[1]
		streamIdx := findPDFKeyword(data, bodyStart, "stream")
		endObjIdx := findPDFKeyword(data, bodyStart, "endobj")

		if streamIdx != -1 && (endObjIdx == -1 || streamIdx < endObjIdx) {
			dictBody := data[bodyStart:streamIdx]
			streamStart := streamIdx + len("stream")
			if streamStart < len(data) && data[streamStart] == '\r' {
				streamStart++
				if streamStart < len(data) && data[streamStart] == '\n' {
					streamStart++
				}
			} else if streamStart < len(data) && data[streamStart] == '\n' {
				streamStart++
			}

			value := parsePDFValueBytes(dictBody)
			streamEnd := -1
			if dict, ok := value.(map[string]any); ok {
				if length, ok := dict["Length"].(float64); ok && length >= 0 && isIntegral(length) {
					end := streamStart + int(length)
					if end <= len(data) {
						probe := end
						for probe < len(data) && isPDFWhitespace(data[probe]) {
							probe++
						}
						if bytes.HasPrefix(data[probe:], []byte("endstream")) {
							streamEnd = end
						}
					}
				}
			}
			if streamEnd == -1 {
				if rel := bytes.Index(data[streamStart:], []byte("endstream")); rel >= 0 {
					streamEnd = streamStart + rel
				} else if endObjIdx > streamStart {
					streamEnd = endObjIdx
				} else {
					streamEnd = len(data)
				}
			}

			streamData := trimTrailingPDFEOL(data[streamStart:streamEnd])
			objects[num] = &pdfObj{value: value, stream: streamData, hasStream: true}

			after := findPDFKeyword(data, streamEnd, "endobj")
			if after == -1 {
				after = findPDFKeyword(data, streamEnd, "stream")
			}
			if after == -1 {
				cursor = streamEnd
			} else if after < len(data) && bytes.HasPrefix(data[after:], []byte("endobj")) {
				cursor = after + len("endobj")
			} else {
				cursor = after + len("stream")
			}
			continue
		}

		if endObjIdx != -1 {
			body := data[bodyStart:endObjIdx]
			objects[num] = &pdfObj{value: parsePDFValueBytes(body)}
			cursor = endObjIdx + len("endobj")
			continue
		}
		break
	}
	return objects
}

func findPDFKeyword(data []byte, from int, keyword string) int {
	if from < 0 {
		from = 0
	}
	for i := from; i+len(keyword) <= len(data); i++ {
		if data[i] != keyword[0] || !bytes.HasPrefix(data[i:], []byte(keyword)) {
			continue
		}
		if i > 0 && !isPDFDelimiter(data[i-1]) {
			continue
		}
		after := i + len(keyword)
		if after < len(data) && !isPDFDelimiter(data[after]) {
			continue
		}
		return i
	}
	return -1
}

func trimTrailingPDFEOL(b []byte) []byte {
	for len(b) > 0 {
		switch b[len(b)-1] {
		case '\r', '\n':
			b = b[:len(b)-1]
		default:
			return b
		}
	}
	return b
}

func isPDFWhitespace(c byte) bool {
	return c == 0 || c == '\t' || c == '\n' || c == '\f' || c == '\r' || c == ' '
}

func isPDFDelimiter(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return isPDFWhitespace(c)
}

func (o *pdfObj) decodedStream() ([]byte, error) {
	if !o.hasStream {
		return nil, errors.New("object has no stream")
	}
	filters := streamFilterNames(o.value)
	if len(filters) == 0 {
		return o.stream, nil
	}
	data := o.stream
	for _, f := range filters {
		switch f {
		case "FlateDecode", "Fl":
			data = inflateTolerant(data)
		default:
			// Unsupported filters are returned as-is rather than failing the
			// whole document; text extraction will simply see no text.
			return data, nil
		}
	}
	return data, nil
}

func streamFilterNames(value any) []string {
	dict, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	filter, ok := dict["Filter"]
	if !ok {
		return nil
	}
	switch f := filter.(type) {
	case pdfName:
		return []string{string(f)}
	case []any:
		var names []string
		for _, entry := range f {
			if n, ok := entry.(pdfName); ok {
				names = append(names, string(n))
			}
		}
		return names
	}
	return nil
}

func inflateTolerant(data []byte) []byte {
	d := trimTrailingPDFEOL(data)
	for len(d) > 0 && isPDFWhitespace(d[0]) {
		d = d[1:]
	}
	if len(d) == 0 {
		return nil
	}
	readZlib := func(candidate []byte) []byte {
		zr, err := zlib.NewReader(bytes.NewReader(candidate))
		if err != nil {
			return nil
		}
		out, readErr := io.ReadAll(zr)
		_ = zr.Close()
		if len(out) > 0 {
			return out
		}
		if readErr != nil {
			return nil
		}
		return out
	}
	readFlate := func(candidate []byte) []byte {
		fr := flate.NewReader(bytes.NewReader(candidate))
		out, readErr := io.ReadAll(fr)
		_ = fr.Close()
		if len(out) > 0 {
			return out
		}
		if readErr != nil {
			return nil
		}
		return out
	}
	for off := 0; off < len(d) && off < 8; off++ {
		if off+1 < len(d) && isZlibHeader(d[off:]) {
			if out := readZlib(d[off:]); len(out) > 0 {
				return out
			}
		}
	}
	if out := readZlib(d); len(out) > 0 {
		return out
	}
	if out := readFlate(d); len(out) > 0 {
		return out
	}
	for off := 1; off <= 2 && off < len(d); off++ {
		if out := readFlate(d[off:]); len(out) > 0 {
			return out
		}
	}
	return nil
}

func isZlibHeader(b []byte) bool {
	if len(b) < 2 {
		return false
	}
	cmf, flg := int(b[0]), int(b[1])
	if cmf&0x0f != 8 {
		return false
	}
	return (cmf*256+flg)%31 == 0
}

// --- PDF tokenizer and generic value parser ---

type pdfTokenKind int

const (
	tkEOF pdfTokenKind = iota
	tkName
	tkString
	tkHex
	tkNumber
	tkKeyword
	tkDictStart
	tkDictEnd
	tkArrayStart
	tkArrayEnd
)

type pdfToken struct {
	kind pdfTokenKind
	s    string
	b    []byte
	num  float64
}

func tokenizePDF(data []byte) []pdfToken {
	var tokens []pdfToken
	i := 0
	for i < len(data) {
		c := data[i]
		if isPDFWhitespace(c) {
			i++
			continue
		}
		if c == '%' {
			for i < len(data) && data[i] != '\n' && data[i] != '\r' {
				i++
			}
			continue
		}
		switch c {
		case '<':
			if i+1 < len(data) && data[i+1] == '<' {
				tokens = append(tokens, pdfToken{kind: tkDictStart})
				i += 2
			} else {
				i++
				var hexDigits []byte
				for i < len(data) && data[i] != '>' {
					if isHexDigit(data[i]) {
						hexDigits = append(hexDigits, data[i])
					}
					i++
				}
				if i < len(data) {
					i++
				}
				tokens = append(tokens, pdfToken{kind: tkHex, b: decodeHexDigits(hexDigits)})
			}
		case '>':
			if i+1 < len(data) && data[i+1] == '>' {
				tokens = append(tokens, pdfToken{kind: tkDictEnd})
				i += 2
			} else {
				i++
			}
		case '[':
			tokens = append(tokens, pdfToken{kind: tkArrayStart})
			i++
		case ']':
			tokens = append(tokens, pdfToken{kind: tkArrayEnd})
			i++
		case '(':
			literal, next := readPDFLiteralString(data, i)
			tokens = append(tokens, pdfToken{kind: tkString, b: literal})
			i = next
		case '/':
			i++
			var name bytes.Buffer
			for i < len(data) && !isPDFDelimiter(data[i]) {
				if data[i] == '#' && i+2 < len(data) && isHexDigit(data[i+1]) && isHexDigit(data[i+2]) {
					name.WriteByte(byte(hexVal(data[i+1])*16 + hexVal(data[i+2])))
					i += 3
					continue
				}
				name.WriteByte(data[i])
				i++
			}
			tokens = append(tokens, pdfToken{kind: tkName, s: name.String()})
		default:
			if c == '+' || c == '-' || c == '.' || (c >= '0' && c <= '9') {
				start := i
				i++
				for i < len(data) && !isPDFDelimiter(data[i]) {
					i++
				}
				raw := string(data[start:i])
				if f, err := strconv.ParseFloat(raw, 64); err == nil {
					tokens = append(tokens, pdfToken{kind: tkNumber, num: f})
				} else {
					tokens = append(tokens, pdfToken{kind: tkKeyword, s: raw})
				}
				continue
			}
			start := i
			for i < len(data) && !isPDFDelimiter(data[i]) {
				i++
			}
			tokens = append(tokens, pdfToken{kind: tkKeyword, s: string(data[start:i])})
		}
	}
	return tokens
}

func readPDFLiteralString(data []byte, i int) ([]byte, int) {
	var out []byte
	depth := 1
	i++ // skip '('
	for i < len(data) && depth > 0 {
		c := data[i]
		if c == '\\' {
			i++
			if i >= len(data) {
				break
			}
			esc := data[i]
			switch esc {
			case 'n':
				out = append(out, '\n')
				i++
			case 'r':
				out = append(out, '\r')
				i++
			case 't':
				out = append(out, '\t')
				i++
			case 'b':
				out = append(out, '\b')
				i++
			case 'f':
				out = append(out, '\f')
				i++
			case '(', ')', '\\':
				out = append(out, esc)
				i++
			case '\r':
				i++
				if i < len(data) && data[i] == '\n' {
					i++
				}
			case '\n':
				i++
			default:
				if esc >= '0' && esc <= '7' {
					value := 0
					count := 0
					for count < 3 && i < len(data) && data[i] >= '0' && data[i] <= '7' {
						value = value*8 + int(data[i]-'0')
						i++
						count++
					}
					out = append(out, byte(value))
				} else {
					out = append(out, esc)
					i++
				}
			}
			continue
		}
		if c == '(' {
			depth++
			out = append(out, c)
			i++
			continue
		}
		if c == ')' {
			depth--
			if depth > 0 {
				out = append(out, c)
			}
			i++
			continue
		}
		out = append(out, c)
		i++
	}
	return out, i
}

func decodeHexDigits(digits []byte) []byte {
	if len(digits)%2 == 1 {
		digits = append(append([]byte(nil), digits...), '0')
	}
	out := make([]byte, len(digits)/2)
	for i := 0; i < len(out); i++ {
		out[i] = byte(hexVal(digits[2*i])*16 + hexVal(digits[2*i+1]))
	}
	return out
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return 0
}

func parsePDFValueBytes(data []byte) any {
	tokens := tokenizePDF(data)
	idx := 0
	return parsePDFValue(tokens, &idx)
}

func parsePDFValue(tokens []pdfToken, idx *int) any {
	if *idx >= len(tokens) {
		return nil
	}
	tok := tokens[*idx]
	*idx++
	switch tok.kind {
	case tkDictStart:
		dict := map[string]any{}
		for *idx < len(tokens) && tokens[*idx].kind != tkDictEnd {
			keyTok := tokens[*idx]
			if keyTok.kind != tkName {
				*idx++
				continue
			}
			*idx++
			dict[keyTok.s] = parsePDFValue(tokens, idx)
		}
		if *idx < len(tokens) && tokens[*idx].kind == tkDictEnd {
			*idx++
		}
		return dict
	case tkArrayStart:
		arr := []any{}
		for *idx < len(tokens) && tokens[*idx].kind != tkArrayEnd {
			arr = append(arr, parsePDFValue(tokens, idx))
		}
		if *idx < len(tokens) && tokens[*idx].kind == tkArrayEnd {
			*idx++
		}
		return arr
	case tkName:
		return pdfName(tok.s)
	case tkString:
		return pdfString(tok.b)
	case tkHex:
		return pdfString(tok.b)
	case tkNumber:
		if *idx+1 < len(tokens) && tokens[*idx].kind == tkNumber &&
			tokens[*idx+1].kind == tkKeyword && tokens[*idx+1].s == "R" &&
			isIntegral(tok.num) && isIntegral(tokens[*idx].num) {
			num := int(tok.num)
			*idx += 2
			return pdfRef{num: num}
		}
		return tok.num
	case tkKeyword:
		switch tok.s {
		case "true":
			return true
		case "false":
			return false
		case "null":
			return nil
		default:
			return pdfKeyword(tok.s)
		}
	}
	return nil
}

func isIntegral(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v == math.Trunc(v)
}

// --- CMap parsing and decoding ---

type cmap struct {
	mapping map[string]string
	lens    []int
}

func newCMap() *cmap {
	return &cmap{mapping: map[string]string{}}
}

func (c *cmap) noteLen(n int) {
	if n <= 0 {
		return
	}
	for _, existing := range c.lens {
		if existing == n {
			return
		}
	}
	c.lens = append(c.lens, n)
	sort.Sort(sort.Reverse(sort.IntSlice(c.lens)))
}

func (c *cmap) addMapping(src, dst []byte) {
	if len(src) == 0 {
		return
	}
	c.mapping[string(src)] = decodeUTF16BE(dst)
	c.noteLen(len(src))
}

func (c *cmap) addRange(start, end []byte, single []byte, array [][]byte) {
	if len(start) == 0 || len(end) == 0 || len(start) != len(end) {
		return
	}
	startVal := bytesToUint(start)
	endVal := bytesToUint(end)
	if startVal > endVal {
		return
	}
	count := endVal - startVal + 1
	if count > 65536 {
		count = 65536
	}
	if array != nil {
		for k := uint64(0); k < count && int(k) < len(array); k++ {
			code := startVal + k
			c.addMapping(uintToBytes(code, len(start)), array[k])
		}
		return
	}
	if single == nil {
		return
	}
	cur := append([]byte(nil), single...)
	for k := uint64(0); k < count; k++ {
		code := startVal + k
		c.addMapping(uintToBytes(code, len(start)), cur)
		cur = incrementBigEndian(cur)
	}
}

func bytesToUint(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		v = (v << 8) | uint64(c)
	}
	return v
}

func uintToBytes(v uint64, n int) []byte {
	out := make([]byte, n)
	for i := n - 1; i >= 0; i-- {
		out[i] = byte(v & 0xff)
		v >>= 8
	}
	return out
}

func incrementBigEndian(b []byte) []byte {
	out := append([]byte(nil), b...)
	for i := len(out) - 1; i >= 0; i-- {
		if out[i] == 0xff {
			out[i] = 0
			continue
		}
		out[i]++
		return out
	}
	return out
}

func decodeUTF16BE(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	even := len(b) - len(b)%2
	units := make([]uint16, 0, even/2)
	for i := 0; i < even; i += 2 {
		units = append(units, uint16(b[i])<<8|uint16(b[i+1]))
	}
	s := string(utf16.Decode(units))
	if len(b)%2 == 1 {
		s += string(rune(b[len(b)-1]))
	}
	return s
}

func parseCMap(data []byte) *cmap {
	cm := newCMap()
	tokens := tokenizePDF(data)
	i := 0
	for i < len(tokens) {
		tok := tokens[i]
		if tok.kind != tkKeyword {
			i++
			continue
		}
		switch tok.s {
		case "beginbfchar":
			i++
			for i < len(tokens) {
				if tokens[i].kind == tkKeyword && tokens[i].s == "endbfchar" {
					i++
					break
				}
				if tokens[i].kind == tkHex {
					src := tokens[i].b
					i++
					if i < len(tokens) && tokens[i].kind == tkHex {
						cm.addMapping(src, tokens[i].b)
						i++
					}
					continue
				}
				i++
			}
		case "beginbfrange":
			i++
			for i < len(tokens) {
				if tokens[i].kind == tkKeyword && tokens[i].s == "endbfrange" {
					i++
					break
				}
				if tokens[i].kind == tkHex {
					start := tokens[i].b
					i++
					if i < len(tokens) && tokens[i].kind == tkHex {
						end := tokens[i].b
						i++
						if i < len(tokens) {
							if tokens[i].kind == tkHex {
								cm.addRange(start, end, tokens[i].b, nil)
								i++
							} else if tokens[i].kind == tkArrayStart {
								i++
								var targets [][]byte
								for i < len(tokens) && tokens[i].kind != tkArrayEnd {
									if tokens[i].kind == tkHex {
										targets = append(targets, tokens[i].b)
									}
									i++
								}
								if i < len(tokens) {
									i++
								}
								cm.addRange(start, end, nil, targets)
							}
						}
					}
					continue
				}
				i++
			}
		default:
			i++
		}
	}
	return cm
}

func decodePDFBytes(b []byte, cm *cmap) string {
	if cm == nil || len(cm.mapping) == 0 {
		return decodeLatin1(b)
	}
	var out strings.Builder
	for i := 0; i < len(b); {
		matched := false
		for _, cl := range cm.lens {
			if cl <= 0 || i+cl > len(b) {
				continue
			}
			if s, ok := cm.mapping[string(b[i:i+cl])]; ok {
				out.WriteString(s)
				i += cl
				matched = true
				break
			}
		}
		if !matched {
			out.WriteRune(rune(b[i]))
			i++
		}
	}
	return out.String()
}

func decodeLatin1(b []byte) string {
	var out strings.Builder
	for _, c := range b {
		out.WriteRune(rune(c))
	}
	return out.String()
}

// --- Object resolution helpers ---

func collectFontCMaps(objects map[int]*pdfObj) map[int]*cmap {
	result := map[int]*cmap{}
	for num, obj := range objects {
		dict, ok := obj.value.(map[string]any)
		if !ok {
			continue
		}
		toUnicode, ok := dict["ToUnicode"]
		if !ok {
			continue
		}
		ref, ok := toUnicode.(pdfRef)
		if !ok {
			continue
		}
		target, ok := objects[ref.num]
		if !ok || !target.hasStream {
			continue
		}
		stream, err := target.decodedStream()
		if err != nil || len(stream) == 0 {
			continue
		}
		cm := parseCMap(stream)
		if len(cm.mapping) > 0 {
			result[num] = cm
		}
	}
	return result
}

func resolvePDFValue(v any, objects map[int]*pdfObj, depth int) any {
	if depth > 10 {
		return nil
	}
	if ref, ok := v.(pdfRef); ok {
		obj, exists := objects[ref.num]
		if !exists {
			return nil
		}
		return resolvePDFValue(obj.value, objects, depth+1)
	}
	return v
}

func collectPages(objects map[int]*pdfObj, fontCMaps map[int]*cmap) []pdfPage {
	var pages []pdfPage
	for num, obj := range objects {
		dict, ok := obj.value.(map[string]any)
		if !ok {
			continue
		}
		if typ, ok := dict["Type"].(pdfName); !ok || typ != "Page" {
			continue
		}
		page := pdfPage{num: num, fonts: map[string]*cmap{}}
		resources := resolvePDFValue(dict["Resources"], objects, 0)
		if resDict, ok := resources.(map[string]any); ok {
			fontValue := resolvePDFValue(resDict["Font"], objects, 0)
			if fontDict, ok := fontValue.(map[string]any); ok {
				for name, entry := range fontDict {
					if ref, ok := entry.(pdfRef); ok {
						if cm, exists := fontCMaps[ref.num]; exists {
							page.fonts[name] = cm
						}
					}
				}
			}
		}
		collectContentStreams(dict["Contents"], objects, 0, &page.streams)
		pages = append(pages, page)
	}
	return pages
}

func collectContentStreams(v any, objects map[int]*pdfObj, depth int, out *[][]byte) {
	if depth > 10 || v == nil {
		return
	}
	switch x := v.(type) {
	case pdfRef:
		obj, ok := objects[x.num]
		if !ok {
			return
		}
		if obj.hasStream {
			if stream, err := obj.decodedStream(); err == nil && len(stream) > 0 {
				*out = append(*out, stream)
			}
			return
		}
		collectContentStreams(obj.value, objects, depth+1, out)
	case []any:
		for _, entry := range x {
			collectContentStreams(entry, objects, depth+1, out)
		}
	}
}

// --- Content stream text extraction ---

type pdfTextState struct {
	curX      float64
	curY      float64
	lastX     float64
	lastY     float64
	leading   float64
	fontSize  float64
	wordSpace float64
	charSpace float64
	hasLast   bool
	cmap      *cmap
}

func extractContentText(content []byte, fonts map[string]*cmap) string {
	tokens := tokenizePDF(content)
	state := pdfTextState{fontSize: 12}
	var out strings.Builder
	var operands []any

	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		switch tok.kind {
		case tkNumber:
			operands = append(operands, tok.num)
		case tkString, tkHex:
			operands = append(operands, pdfString(tok.b))
		case tkName:
			operands = append(operands, pdfName(tok.s))
		case tkArrayStart:
			arr, next := parseContentArray(tokens, i+1)
			operands = append(operands, arr)
			i = next - 1
		case tkDictStart:
			idx := i
			parsePDFValue(tokens, &idx)
			i = idx - 1
		case tkKeyword:
			switch tok.s {
			case "BT":
				state.curX = 0
				state.curY = 0
				state.leading = 0
			case "Tf":
				if name, ok := lastPDFName(operands); ok {
					state.cmap = fonts[name]
				}
				if size, ok := lastPDFNumber(operands); ok && size > 0 {
					state.fontSize = size
				}
			case "Td":
				if tx, ty, ok := lastTwoNumbers(operands); ok {
					state.curX += tx
					state.curY += ty
				}
			case "TD":
				if tx, ty, ok := lastTwoNumbers(operands); ok {
					state.curX += tx
					state.curY += ty
					state.leading = -ty
				}
			case "Tm":
				if vals, ok := lastNNumbers(operands, 6); ok {
					state.curX = vals[4]
					state.curY = vals[5]
				}
			case "TL":
				if leading, ok := lastPDFNumber(operands); ok {
					state.leading = leading
				}
			case "T*":
				state.curY -= state.leading
			case "Tj":
				if s, ok := lastPDFString(operands); ok {
					showPDFText(&out, &state, s)
				}
			case "TJ":
				if arr, ok := lastPDFArray(operands); ok {
					for _, entry := range arr {
						switch item := entry.(type) {
						case float64:
							state.curX += -item / 1000.0 * state.fontSize
						case pdfString:
							showPDFText(&out, &state, item)
						}
					}
				}
			case "'":
				state.curY -= state.leading
				if s, ok := lastPDFString(operands); ok {
					showPDFText(&out, &state, s)
				}
			case "\"":
				if nums, ok := lastNNumbers(operands, 2); ok {
					state.wordSpace = nums[0]
					state.charSpace = nums[1]
				}
				state.curY -= state.leading
				if s, ok := lastPDFString(operands); ok {
					showPDFText(&out, &state, s)
				}
			}
			operands = operands[:0]
		}
	}
	return out.String()
}

func parseContentArray(tokens []pdfToken, start int) ([]any, int) {
	arr := []any{}
	i := start
	for i < len(tokens) && tokens[i].kind != tkArrayEnd {
		switch tokens[i].kind {
		case tkArrayStart:
			sub, next := parseContentArray(tokens, i+1)
			arr = append(arr, sub)
			i = next
		case tkNumber:
			arr = append(arr, tokens[i].num)
			i++
		case tkString, tkHex:
			arr = append(arr, pdfString(tokens[i].b))
			i++
		case tkName:
			arr = append(arr, pdfName(tokens[i].s))
			i++
		case tkDictStart:
			idx := i
			parsePDFValue(tokens, &idx)
			i = idx
		default:
			i++
		}
	}
	if i < len(tokens) {
		i++
	}
	return arr, i
}

func showPDFText(out *strings.Builder, state *pdfTextState, raw pdfString) {
	decoded := decodePDFBytes([]byte(raw), state.cmap)
	if decoded == "" {
		return
	}
	fontSize := state.fontSize
	if fontSize <= 0 {
		fontSize = 12
	}
	if state.hasLast {
		dy := math.Abs(state.curY - state.lastY)
		threshold := fontSize * 0.3
		if threshold < 0.5 {
			threshold = 0.5
		}
		if dy > threshold {
			existing := out.String()
			if len(existing) > 0 && !strings.HasSuffix(existing, "\n") {
				out.WriteByte('\n')
			}
		} else {
			dx := state.curX - state.lastX
			existing := out.String()
			if dx > fontSize*0.25 && len(existing) > 0 &&
				!strings.HasSuffix(existing, " ") && !strings.HasSuffix(existing, "\n") {
				out.WriteByte(' ')
			}
		}
	}
	out.WriteString(decoded)
	count := utf8.RuneCountInString(decoded)
	advance := float64(count) * fontSize * 0.5
	if count > 0 && advance < fontSize*0.5 {
		advance = fontSize * 0.5
	}
	state.curX += advance
	state.lastX = state.curX
	state.lastY = state.curY
	state.hasLast = true
}

func lastPDFNumber(operands []any) (float64, bool) {
	for i := len(operands) - 1; i >= 0; i-- {
		if v, ok := operands[i].(float64); ok {
			return v, true
		}
	}
	return 0, false
}

func lastPDFName(operands []any) (string, bool) {
	for i := len(operands) - 1; i >= 0; i-- {
		if v, ok := operands[i].(pdfName); ok {
			return string(v), true
		}
	}
	return "", false
}

func lastPDFString(operands []any) (pdfString, bool) {
	for i := len(operands) - 1; i >= 0; i-- {
		if v, ok := operands[i].(pdfString); ok {
			return v, true
		}
	}
	return nil, false
}

func lastPDFArray(operands []any) ([]any, bool) {
	for i := len(operands) - 1; i >= 0; i-- {
		if v, ok := operands[i].([]any); ok {
			return v, true
		}
	}
	return nil, false
}

func lastTwoNumbers(operands []any) (float64, float64, bool) {
	vals, ok := lastNNumbers(operands, 2)
	if !ok {
		return 0, 0, false
	}
	return vals[0], vals[1], true
}

func lastNNumbers(operands []any, n int) ([]float64, bool) {
	vals := make([]float64, 0, n)
	for i := len(operands) - 1; i >= 0 && len(vals) < n; i-- {
		if v, ok := operands[i].(float64); ok {
			vals = append(vals, v)
		}
	}
	if len(vals) < n {
		return nil, false
	}
	for i, j := 0, len(vals)-1; i < j; i, j = i+1, j-1 {
		vals[i], vals[j] = vals[j], vals[i]
	}
	return vals, true
}
