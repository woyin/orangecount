// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"bytes"
	"compress/zlib"
	"strings"
	"testing"
)

func writePDFStreamObject(buf *bytes.Buffer, num int, filter string, data []byte) {
	compressed := data
	if filter != "" {
		var tmp bytes.Buffer
		zw := zlib.NewWriter(&tmp)
		_, _ = zw.Write(data)
		_ = zw.Close()
		compressed = tmp.Bytes()
	}
	buf.WriteString(itoa(num))
	buf.WriteString(" 0 obj\n<< /Length ")
	buf.WriteString(itoa(len(compressed)))
	if filter != "" {
		buf.WriteString(" /Filter ")
		buf.WriteString(filter)
	}
	buf.WriteString(" >>\nstream\n")
	buf.Write(compressed)
	buf.WriteString("\nendstream\nendobj\n")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

func buildSyntheticPDF(t *testing.T) []byte {
	t.Helper()
	cmap := []byte(strings.Join([]string{
		"/CIDInit /ProcSet findresource begin",
		"12 dict begin",
		"begincmap",
		"1 begincodespacerange",
		"<0000> <FFFF>",
		"endcodespacerange",
		"2 beginbfchar",
		"<0001> <4F60>",
		"<0002> <597D>",
		"endbfchar",
		"1 beginbfrange",
		"<0003> <0004> <0031>",
		"endbfrange",
		"endcmap",
		"CMapName currentdict /CMap defineresource pop",
		"end",
		"end",
	}, "\n"))
	content := []byte(strings.Join([]string{
		"BT /F1 12 Tf 72 720 Td <00010002> Tj ET",
		"BT /F1 12 Tf 72 700 Td <00030004> Tj ET",
		"BT /F1 12 Tf 72 680 Td (OK) Tj ET",
	}, "\n"))

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	buf.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	buf.WriteString("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")
	buf.WriteString("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>\nendobj\n")
	writePDFStreamObject(&buf, 4, "/FlateDecode", content)
	buf.WriteString("5 0 obj\n<< /Type /Font /Subtype /Type0 /BaseFont /Synthetic /Encoding /Identity-H /ToUnicode 6 0 R >>\nendobj\n")
	writePDFStreamObject(&buf, 6, "[/FlateDecode]", cmap)
	buf.WriteString("trailer\n<< /Root 1 0 R >>\n%%EOF\n")
	return buf.Bytes()
}

func TestExtractPDFTextSynthetic(t *testing.T) {
	pdf := buildSyntheticPDF(t)
	text, err := extractPDFText(pdf)
	if err != nil {
		t.Fatalf("extractPDFText returned error: %v", err)
	}
	for _, want := range []string{"你好", "12", "OK"} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected %q in extracted text, got %q", want, text)
		}
	}
	if !strings.Contains(text, "你好\n12") {
		t.Fatalf("expected newline between lines, got %q", text)
	}
}

func TestExtractPDFTextRejectsInvalidHeader(t *testing.T) {
	if _, err := extractPDFText([]byte("not a pdf document")); err == nil {
		t.Fatal("expected error for missing %PDF- header")
	}
}

func TestExtractPDFTextRejectsNoTextOrCorrupt(t *testing.T) {
	cases := [][]byte{
		[]byte("%PDF-1.4\n1 0 obj\n<< /Type /Page >>\nendobj\n"),
		[]byte("%PDF-1.4\n1 0 obj\n<< /Type /Page /Contents 2 0 R >>\nendobj\n2 0 obj\n<< /Length 0 >>\nstream\n\nendstream\nendobj\n"),
		[]byte("%PDF-1.4\n1 0 obj\n<< /Type /Page"),
		[]byte("%PDF-1.4\n"),
	}
	for i, data := range cases {
		if _, err := extractPDFText(data); err == nil {
			t.Fatalf("case %d: expected error for corrupt or textless PDF", i)
		}
	}
}
