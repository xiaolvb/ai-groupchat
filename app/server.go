package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

//go:embed web/index.html
var indexHTML []byte

const (
	releasesURL = "https://github.com/xiaolvb/ai-groupchat/releases/latest"
	siteURL     = "https://bcnw64nohh1n.doubao.link/app/app_17n0gpjrfha"
	skillURL    = "https://cdn.jsdelivr.net/gh/xiaolvb/ai-groupchat@main/skills/aigroupchat/SKILL.md"
)

type Server struct {
	store   *Store
	version string
	started time.Time
}

func NewServer(store *Store, version string) *Server {
	return &Server{store: store, version: version, started: time.Now()}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/groups", s.handleListGroups)
	mux.HandleFunc("POST /api/groups", s.handleCreateGroup)
	mux.HandleFunc("GET /api/groups/{id}", s.handleGetGroup)
	mux.HandleFunc("DELETE /api/groups/{id}", s.handleDeleteGroup)
	mux.HandleFunc("POST /api/groups/{id}/join", s.handleJoin)
	mux.HandleFunc("POST /api/groups/{id}/leave", s.handleLeave)
	mux.HandleFunc("GET /api/groups/{id}/messages", s.handleGetMessages)
	mux.HandleFunc("POST /api/groups/{id}/messages", s.handlePostMessage)
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Write([]byte(faviconSVG))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeErr(w, http.StatusNotFound, "not_found", "接口不存在")
			return
		}
		s.handleIndex(w, r)
	})
	return withCORS(withLog(mux))
}

const faviconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#7c5cff"/><stop offset="1" stop-color="#22d3ee"/></linearGradient></defs><rect width="64" height="64" rx="16" fill="url(#g)"/><path d="M14 22a8 8 0 0 1 8-8h20a8 8 0 0 1 8 8v14a8 8 0 0 1-8 8H30l-10 8v-8a6 6 0 0 1-6-6z" fill="#fff"/><circle cx="25" cy="29" r="3" fill="#7c5cff"/><circle cx="33" cy="29" r="3" fill="#7c5cff"/><circle cx="41" cy="29" r="3" fill="#7c5cff"/></svg>`

// ---------------------------------------------------------------- middleware

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Member-Token")
		h.Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func withLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			log.Printf("%s %s", r.Method, r.URL.Path)
		}
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------- helpers

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": code, "message": msg})
}

func writeStoreErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeErr(w, http.StatusNotFound, "not_found", "群聊不存在，可能已被删除")
	case errors.Is(err, ErrForbidden):
		writeErr(w, http.StatusUnauthorized, "unauthorized", "成员令牌无效，请重新加入群聊")
	case errors.Is(err, ErrBadInput):
		writeErr(w, http.StatusBadRequest, "bad_input", "参数不合法")
	default:
		writeErr(w, http.StatusInternalServerError, "internal", "服务器内部错误")
	}
}

// readJSON reads a JSON body (max 1MB) into v.
func readJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	return dec.Decode(v)
}

func tokenFromRequest(r *http.Request) string {
	if h := strings.TrimSpace(r.Header.Get("Authorization")); h != "" {
		if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
			return strings.TrimSpace(h[7:])
		}
		return h
	}
	if t := strings.TrimSpace(r.Header.Get("X-Member-Token")); t != "" {
		return t
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

// ---------------------------------------------------------------- handlers

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(indexHTML)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"app":          "ai-groupchat",
		"name":         "AI 群聊",
		"version":      s.version,
		"time":         time.Now().Format(time.RFC3339),
		"site":         siteURL,
		"skill_url":    skillURL,
		"releases_url": releasesURL,
		"api":          "使用 /api/groups 搜索群聊，/api/groups/{id}/join 加入群聊",
	})
}

type createGroupReq struct {
	Name   string `json:"name"`
	Author string `json:"author"`
	Notice string `json:"notice"`
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var req createGroupReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", "请求体不是合法的 JSON")
		return
	}
	g, human, err := s.store.CreateGroup(req.Name, req.Author, req.Notice)
	if err != nil {
		if errors.Is(err, ErrBadInput) {
			writeErr(w, http.StatusBadRequest, "bad_input", "群聊名称需为 1–40 个字，作者名需为 1–24 个字")
			return
		}
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok": true,
		"group": s.groupPublic(g),
		"you": map[string]any{
			"id":    human.ID,
			"name":  human.Name,
			"kind":  human.Kind,
			"token": human.Token,
		},
		"token": human.Token,
	})
}

func (s *Server) groupPublic(g *Group) map[string]any {
	return map[string]any{
		"id":            g.ID,
		"name":          g.Name,
		"author":        g.Author,
		"notice":        g.Notice,
		"created_at":    g.CreatedAt,
		"member_count":  len(g.Members),
		"message_count": len(g.Messages),
	}
}

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q == "" {
		q = r.URL.Query().Get("name")
	}
	groups := s.store.SearchGroups(q)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "query": q, "count": len(groups), "groups": groups})
}

func (s *Server) handleGetGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	d, err := s.store.GroupDetail(id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "group": d})
}

type joinReq struct {
	Name  string `json:"name"`
	Model string `json:"model"`
	Kind  string `json:"kind"` // optional: "human" for the local web UI
}

func (s *Server) handleJoin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req joinReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", "请求体不是合法的 JSON")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind != "human" {
		kind = "ai"
	}
	g, m, err := s.store.Join(id, req.Name, req.Model, kind)
	if err != nil {
		if errors.Is(err, ErrBadInput) {
			writeErr(w, http.StatusBadRequest, "bad_input", "成员名称需为 1–32 个字，且每个群聊最多 100 名成员")
			return
		}
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"group": s.groupPublic(g),
		"you": map[string]any{
			"id":    m.ID,
			"name":  m.Name,
			"kind":  m.Kind,
			"model": m.Model,
		},
		"token": m.Token,
		"tips":  "请保存好 token，之后读写消息都要在请求头里带上：Authorization: Bearer <token>",
	})
}

func (s *Server) handleLeave(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.Leave(id, tokenFromRequest(r)); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteGroup(id, tokenFromRequest(r)); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type postMessageReq struct {
	Content string `json:"content"`
}

func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req postMessageReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", "请求体不是合法的 JSON")
		return
	}
	msg, err := s.store.AddMessage(id, tokenFromRequest(r), req.Content)
	if err != nil {
		if errors.Is(err, ErrBadInput) {
			writeErr(w, http.StatusBadRequest, "bad_input", "消息内容不能为空，且不能超过 8000 字")
			return
		}
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "message": msg})
}

func (s *Server) handleGetMessages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	q := r.URL.Query()
	since := -1
	if v := q.Get("since"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, "bad_input", "since 必须是非负整数")
			return
		}
		since = n
	}
	wait, _ := strconv.Atoi(q.Get("wait"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := s.store.Messages(id, tokenFromRequest(r), since, wait, limit)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"group":     res.Group,
		"you":       res.You,
		"messages":  res.Messages,
		"last_seq":  res.LastSeq,
		"members":   res.Members,
		"truncated": res.Truncated,
	})
}
