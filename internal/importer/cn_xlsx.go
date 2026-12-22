// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// readXLSXRows reads the first worksheet of an XLSX archive using only the Go
// standard library. Shared strings, inline strings and plain value cells are
// resolved, and cells are aligned by their A1/B1/AA1 column references.
func readXLSXRows(data []byte) ([][]string, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("无效的 XLSX: %w", err)
	}
	var shared []string
	var sheet *zip.File
	for _, file := range reader.File {
		name := strings.ToLower(file.Name)
		switch {
		case name == "xl/sharedstrings.xml":
			stringsValue, err := xlsxReadSharedStrings(file)
			if err != nil {
				return nil, err
			}
			shared = stringsValue
		case strings.HasPrefix(name, "xl/worksheets/") && strings.HasSuffix(name, ".xml"):
			if sheet == nil || name < strings.ToLower(sheet.Name) {
				sheet = file
			}
		}
	}
	if sheet == nil {
		return nil, fmt.Errorf("XLSX 缺少 worksheet")
	}
	return xlsxReadWorksheet(sheet, shared)
}

func xlsxOpen(file *zip.File) (io.ReadCloser, error) {
	rc, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("读取 XLSX 条目 %s: %w", file.Name, err)
	}
	return rc, nil
}

func xlsxReadSharedStrings(file *zip.File) ([]string, error) {
	rc, err := xlsxOpen(file)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	decoder := xml.NewDecoder(rc)
	var list []string
	var buf strings.Builder
	inSI := false
	inText := false
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("无效的 XLSX sharedStrings: %w", err)
		}
		switch t := token.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				buf.Reset()
			case "t":
				if inSI {
					inText = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "si":
				if inSI {
					list = append(list, buf.String())
					inSI = false
					inText = false
				}
			}
		case xml.CharData:
			if inSI && inText {
				buf.Write(t)
			}
		}
	}
	return list, nil
}

func xlsxReadWorksheet(file *zip.File, shared []string) ([][]string, error) {
	rc, err := xlsxOpen(file)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	decoder := xml.NewDecoder(rc)
	var rows [][]string
	var row []string
	var buf strings.Builder
	inRow := false
	inCell := false
	inValue := false
	inInline := false
	inText := false
	cellType := ""
	cellColumn := -1
	nextColumn := 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("无效的 XLSX 工作表: %w", err)
		}
		switch t := token.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				inRow = true
				row = nil
				nextColumn = 0
			case "c":
				if !inRow {
					continue
				}
				inCell = true
				cellType = ""
				cellColumn = -1
				for _, attr := range t.Attr {
					switch attr.Name.Local {
					case "r":
						cellColumn = xlsxColumnIndex(attr.Value)
					case "t":
						cellType = attr.Value
					}
				}
				if cellColumn < 0 {
					cellColumn = nextColumn
				}
				nextColumn = cellColumn + 1
				buf.Reset()
			case "v":
				if inCell {
					inValue = true
				}
			case "is":
				if inCell {
					inInline = true
				}
			case "t":
				if inCell && inInline {
					inText = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				if inText {
					inText = false
				}
			case "is":
				if inInline {
					inInline = false
				}
			case "v":
				if inValue {
					inValue = false
				}
			case "c":
				if !inCell {
					continue
				}
				value := buf.String()
				if cellType == "s" {
					index, convErr := strconv.Atoi(strings.TrimSpace(value))
					if convErr == nil && index >= 0 && index < len(shared) {
						value = shared[index]
					} else {
						value = ""
					}
				}
				if cellColumn < 0 {
					cellColumn = 0
				}
				for len(row) <= cellColumn {
					row = append(row, "")
				}
				row[cellColumn] = value
				inCell = false
				inValue = false
				inInline = false
				inText = false
				buf.Reset()
			case "row":
				if inRow {
					rows = append(rows, row)
					row = nil
					inRow = false
				}
			}
		case xml.CharData:
			if inCell && (inValue || inText) {
				buf.Write(t)
			}
		}
	}
	return rows, nil
}

// xlsxColumnIndex converts a cell reference such as A1 or AA1 into a zero-based
// column index. It returns -1 when the reference carries no column letters.
func xlsxColumnIndex(ref string) int {
	index := 0
	seen := false
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c < 'A' || c > 'Z' {
			break
		}
		index = index*26 + int(c-'A') + 1
		seen = true
	}
	if !seen {
		return -1
	}
	return index - 1
}
