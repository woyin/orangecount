// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package web

import (
	"bytes"
	"errors"
	"html/template"
	"net/http"
	"strings"
	"unicode/utf8"

	"orangecount/internal/authoring"
)

// Browsers normalize textarea newlines. With mixed endings only restore by
// line number when there are as many separators as in the original file.
func repairLineEndings(original []byte, content string) (string, bool) {
	lf := strings.ReplaceAll(content, "\r\n", "\n")
	crlf := bytes.Count(original, []byte("\r\n"))
	if crlf == 0 {
		return lf, true
	}
	count := bytes.Count(original, []byte("\n"))
	if count == crlf {
		return strings.ReplaceAll(lf, "\n", "\r\n"), true
	}
	if strings.Count(lf, "\n") != count {
		return "", false
	}
	var out strings.Builder
	for i, c := range original {
		if c != '\n' {
			continue
		}
		line, rest, _ := strings.Cut(lf, "\n")
		out.WriteString(line)
		if i > 0 && original[i-1] == '\r' {
			out.WriteByte('\r')
		}
		out.WriteByte('\n')
		lf = rest
	}
	out.WriteString(lf)
	return out.String(), true
}

// Serve a source-only page until the first valid snapshot. Never initialize
// the report shell with partial accounting data.
func (s *Server) handleRepair(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	if !loopbackAddr(r.Host) {
		http.Error(w, "loopback host required", http.StatusForbidden)
		return
	}
	if r.URL.Path != "/" {
		http.Error(w, "repair required", http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	graph, revision, _ := s.store.RepairView()
	if graph == nil || graph.File(graph.Entry) == nil {
		http.Error(w, "ledger changed; reload", http.StatusConflict)
		return
	}
	path := r.URL.Query().Get("file")
	if path == "" {
		path = graph.DisplayPath(graph.Entry)
	}
	file, path, ok := graphFile(graph, path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !utf8.Valid(file.Data) || bytes.IndexByte(file.Data, 0) >= 0 {
		http.Error(w, "repair encoding in an external editor", http.StatusUnprocessableEntity)
		return
	}
	content := string(file.Data)
	diagnostics := diagnosticsPayload(s.store.Diagnostics(), graph)
	status := http.StatusOK
	if r.Method == http.MethodPost {
		if r.Header.Get("Origin") != "http://"+r.Host {
			http.Error(w, "same origin required", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
		if err := r.ParseForm(); err != nil || len(r.PostForm["content"]) != 1 {
			http.Error(w, "invalid repair form", http.StatusBadRequest)
			return
		}
		content = r.PostForm.Get("content")
		if strings.TrimSpace(content) == "" || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
			http.Error(w, "nonempty UTF-8 source required", http.StatusBadRequest)
			return
		}
		content, ok = repairLineEndings(file.Data, content)
		if !ok {
			http.Error(w, "mixed line endings; use an external editor to add or remove lines", http.StatusUnprocessableEntity)
			return
		}
		result, err := s.authoring.Repair(r.Context(), r.PostForm.Get("revision"), path, []byte(content))
		switch {
		case err == nil:
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		case errors.Is(err, authoring.ErrValidation):
			status = http.StatusUnprocessableEntity
			diagnostics = diagnosticsPayload(result.Build.Diagnostics, result.Build.Graph)
		case errors.Is(err, authoring.ErrSnapshotChanged), errors.Is(err, authoring.ErrSourceChanged):
			http.Error(w, "ledger changed; reload before saving", http.StatusConflict)
			return
		default:
			http.Error(w, "repair failed; inspect ledger and backup", http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = repairPage.Execute(w, struct {
		ZH                      bool
		Path, Revision, Content string
		Files                   []string
		Diagnostics             []diagnosticResponse
	}{s.repairLocale == "zh-CN", path, revision, content, graph.DisplayPaths(), diagnostics})
}

var repairPage = template.Must(template.New("repair").Parse(`<!doctype html>
<html lang="{{if .ZH}}zh-CN{{else}}en{{end}}"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>OrangeCount · {{if .ZH}}修复账本{{else}}Repair ledger{{end}}</title>
<style>body{margin:0;background:#f2f2f2;color:#222;font:14px/1.5 system-ui}header,button{background:#0065a3;color:white;padding:10px 18px;border:0}main{max-width:1100px;margin:auto;padding:16px}a{color:#0065a3;margin-right:16px}textarea{display:block;width:100%;height:52vh;box-sizing:border-box;font:14px/1.5 monospace;padding:12px;margin:8px 0;border:1px solid #aaa}li{overflow-wrap:anywhere}button{cursor:pointer}</style>
<header>OrangeCount › {{if .ZH}}修复账本{{else}}Repair ledger{{end}}</header><main>
<p>{{if .ZH}}报表和导入已暂停。每次可修复一个文件。整本校验通过后才会备份并保存，切换文件会丢弃未保存的修改。{{else}}Reports and imports are paused. Edit one file at a time. Backup and save require a valid ledger. Switching files discards unsaved edits.{{end}}</p>
<ul>{{range .Diagnostics}}<li><a href="/?file={{.Path}}">{{.Path}}:{{.Line}}:{{.Column}}</a> <code>{{.Code}}</code> {{.Message}}</li>{{end}}</ul>
<nav>{{range .Files}}<a href="/?file={{.}}">{{.}}</a>{{end}}</nav>
<form method="post" action="/?file={{.Path}}"><input type="hidden" name="revision" value="{{.Revision}}">
<label>{{.Path}}<textarea name="content" wrap="off" spellcheck="false" required>
{{.Content}}</textarea></label>
<button>{{if .ZH}}校验并保存{{else}}Validate and save{{end}}</button></form></main></html>`))
