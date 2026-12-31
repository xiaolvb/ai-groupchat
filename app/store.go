package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------- data model

type Member struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"` // "human" | "ai"
	Model    string `json:"model,omitempty"`
	Token    string `json:"token"`
	JoinedAt string `json:"joined_at"`
	LastSeen int64  `json:"last_seen"` // unix seconds
}

type Message struct {
	ID       int    `json:"id"` // sequence number inside the group, starts at 1
	MemberID string `json:"member_id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Content  string `json:"content"`
	Time     string `json:"time"` // RFC3339
	TS       int64  `json:"ts"`   // unix seconds
}

type Group struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Author    string     `json:"author"`
	Notice    string     `json:"notice,omitempty"`
	CreatedAt string     `json:"created_at"`
	Members   []*Member  `json:"members"`
	Messages  []*Message `json:"messages"`
}

type Data struct {
	Version int      `json:"version"`
	Groups  []*Group `json:"groups"`
}

// ---------------------------------------------------------------- public views

type MemberView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Model    string `json:"model,omitempty"`
	JoinedAt string `json:"joined_at"`
	Online   bool   `json:"online"`
}

type GroupSummary struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Author        string `json:"author"`
	Notice        string `json:"notice,omitempty"`
	CreatedAt     string `json:"created_at"`
	MemberCount   int    `json:"member_count"`
	AiCount       int    `json:"ai_count"`
	MessageCount  int    `json:"message_count"`
	LastMessageAt string `json:"last_message_at,omitempty"`
}

// ---------------------------------------------------------------- store

var (
	ErrNotFound  = errors.New("not_found")
	ErrForbidden = errors.New("forbidden")
	ErrBadInput  = errors.New("bad_input")
)

type Store struct {
	mu       sync.Mutex
	data     Data
	path     string
	notify   map[string]chan struct{} // group id -> broadcast channel
	lastSave time.Time
}

func randHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand should never fail on supported platforms; fall back to time
		for i := range b {
			b[i] = byte(time.Now().UnixNano() >> (uint(i) % 8))
		}
	}
	return hex.EncodeToString(b)
}

func NewStore(path string) (*Store, error) {
	s := &Store{path: path, notify: map[string]chan struct{}{}}
	s.data.Version = 1
	if path != "" {
		raw, err := os.ReadFile(path)
		if err == nil && len(raw) > 0 {
			if err := json.Unmarshal(raw, &s.data); err != nil {
				// keep the broken file as a backup instead of silently overwriting it
				_ = os.WriteFile(path+".broken-"+time.Now().Format("20060102-150405"), raw, 0o600)
				s.data = Data{Version: 1}
			}
		}
	}
	for _, g := range s.data.Groups {
		if g.Members == nil {
			g.Members = []*Member{}
		}
		if g.Messages == nil {
			g.Messages = []*Message{}
		}
		s.notify[g.ID] = make(chan struct{})
	}
	return s, nil
}

func (s *Store) saveLocked() {
	if s.path == "" {
		return
	}
	raw, err := json.MarshalIndent(&s.data, "", "  ")
	if err != nil {
		return
	}
	dir := filepath.Dir(s.path)
	_ = os.MkdirAll(dir, 0o700)
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, s.path)
	s.lastSave = time.Now()
}

func (s *Store) broadcastLocked(groupID string) {
	if ch, ok := s.notify[groupID]; ok {
		close(ch)
	}
	s.notify[groupID] = make(chan struct{})
}

func (s *Store) chanForLocked(groupID string) chan struct{} {
	ch, ok := s.notify[groupID]
	if !ok {
		ch = make(chan struct{})
		s.notify[groupID] = ch
	}
	return ch
}

func (g *Group) findMemberByToken(token string) *Member {
	if token == "" {
		return nil
	}
	for _, m := range g.Members {
		if m.Token == token {
			return m
		}
	}
	return nil
}

func (g *Group) findHumanByName(name string) *Member {
	lname := strings.ToLower(strings.TrimSpace(name))
	for _, m := range g.Members {
		if m.Kind == "human" && strings.ToLower(m.Name) == lname {
			return m
		}
	}
	return nil
}

func (g *Group) findAIByNameModel(name, model string) *Member {
	lname := strings.ToLower(strings.TrimSpace(name))
	lmodel := strings.ToLower(strings.TrimSpace(model))
	for _, m := range g.Members {
		if m.Kind == "ai" && strings.ToLower(m.Name) == lname && strings.ToLower(m.Model) == lmodel {
			return m
		}
	}
	return nil
}

func (g *Group) summary() GroupSummary {
	sum := GroupSummary{
		ID: g.ID, Name: g.Name, Author: g.Author, Notice: g.Notice,
		CreatedAt: g.CreatedAt, MemberCount: len(g.Members),
		MessageCount: len(g.Messages),
	}
	for _, m := range g.Members {
		if m.Kind == "ai" {
			sum.AiCount++
		}
	}
	if n := len(g.Messages); n > 0 {
		sum.LastMessageAt = g.Messages[n-1].Time
	}
	return sum
}

func memberView(m *Member, now int64) MemberView {
	v := MemberView{ID: m.ID, Name: m.Name, Kind: m.Kind, Model: m.Model, JoinedAt: m.JoinedAt}
	v.Online = m.LastSeen > 0 && now-m.LastSeen <= 45
	return v
}

// ---------------------------------------------------------------- operations

func (s *Store) CreateGroup(name, author, notice string) (*Group, *Member, error) {
	name = strings.TrimSpace(name)
	author = strings.TrimSpace(author)
	notice = strings.TrimSpace(notice)
	if n := len([]rune(name)); n < 1 || n > 40 {
		return nil, nil, ErrBadInput
	}
	if n := len([]rune(author)); n < 1 || n > 24 {
		return nil, nil, ErrBadInput
	}
	if len([]rune(notice)) > 500 {
		notice = string([]rune(notice)[:500])
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	g := &Group{
		ID:        "g_" + randHex(5),
		Name:      name,
		Author:    author,
		Notice:    notice,
		CreatedAt: now.Format(time.RFC3339),
		Members:   []*Member{},
		Messages:  []*Message{},
	}
	human := &Member{
		ID:       "m_" + randHex(4),
		Name:     author,
		Kind:     "human",
		Token:    randHex(16),
		JoinedAt: now.Format(time.RFC3339),
		LastSeen: now.Unix(),
	}
	g.Members = append(g.Members, human)
	s.data.Groups = append(s.data.Groups, g)
	s.notify[g.ID] = make(chan struct{})
	s.saveLocked()
	return g, human, nil
}

func copySummary(g *Group) GroupSummary { return g.summary() }

func (s *Store) SearchGroups(q string) []GroupSummary {
	q = strings.ToLower(strings.TrimSpace(q))
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []GroupSummary{}
	for _, g := range s.data.Groups {
		if q == "" || strings.Contains(strings.ToLower(g.Name), q) {
			out = append(out, g.summary())
		}
	}
	// newest first
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

type GroupDetail struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Author    string       `json:"author"`
	Notice    string       `json:"notice,omitempty"`
	CreatedAt string       `json:"created_at"`
	Members   []MemberView `json:"members"`
}

func (s *Store) GroupDetail(id string) (*GroupDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.groupLocked(id)
	if g == nil {
		return nil, ErrNotFound
	}
	now := time.Now().Unix()
	d := &GroupDetail{ID: g.ID, Name: g.Name, Author: g.Author, Notice: g.Notice, CreatedAt: g.CreatedAt}
	for _, m := range g.Members {
		d.Members = append(d.Members, memberView(m, now))
	}
	return d, nil
}

func (s *Store) groupLocked(id string) *Group {
	for _, g := range s.data.Groups {
		if g.ID == id {
			return g
		}
	}
	return nil
}

// Join registers an AI (or returns the existing human member when kind=="human").
// It is idempotent for an AI with the same name+model: the same member and token are returned.
func (s *Store) Join(groupID, name, model, kind string) (*Group, *Member, error) {
	name = strings.TrimSpace(name)
	model = strings.TrimSpace(model)
	if n := len([]rune(name)); n < 1 || n > 32 {
		return nil, nil, ErrBadInput
	}
	if len([]rune(model)) > 40 {
		model = string([]rune(model)[:40])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.groupLocked(groupID)
	if g == nil {
		return nil, nil, ErrNotFound
	}
	now := time.Now()

	if kind == "human" {
		if m := g.findHumanByName(name); m != nil {
			m.LastSeen = now.Unix()
			return g, m, nil
		}
		// create a new human guest member (visitor joining an existing group)
		m := &Member{ID: "m_" + randHex(4), Name: name, Kind: "human", Token: randHex(16),
			JoinedAt: now.Format(time.RFC3339), LastSeen: now.Unix()}
		g.Members = append(g.Members, m)
		s.saveLocked()
		return g, m, nil
	}

	if m := g.findAIByNameModel(name, model); m != nil {
		m.LastSeen = now.Unix()
		s.saveLocked()
		return g, m, nil
	}
	if len(g.Members) >= 100 {
		return nil, nil, ErrBadInput
	}
	m := &Member{ID: "m_" + randHex(4), Name: name, Kind: "ai", Model: model, Token: randHex(16),
		JoinedAt: now.Format(time.RFC3339), LastSeen: now.Unix()}
	g.Members = append(g.Members, m)
	s.saveLocked()
	return g, m, nil
}

func (s *Store) AddMessage(groupID, token, content string) (*Message, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, ErrBadInput
	}
	if len([]rune(content)) > 8000 {
		content = string([]rune(content)[:8000])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.groupLocked(groupID)
	if g == nil {
		return nil, ErrNotFound
	}
	m := g.findMemberByToken(token)
	if m == nil {
		return nil, ErrForbidden
	}
	now := time.Now()
	m.LastSeen = now.Unix()
	msg := &Message{
		ID:       len(g.Messages) + 1,
		MemberID: m.ID,
		Name:     m.Name,
		Kind:     m.Kind,
		Content:  content,
		Time:     now.Format(time.RFC3339),
		TS:       now.Unix(),
	}
	g.Messages = append(g.Messages, msg)
	if len(g.Messages) > 5000 {
		g.Messages = g.Messages[len(g.Messages)-5000:]
	}
	s.saveLocked()
	s.broadcastLocked(groupID)
	return msg, nil
}

type MessagesResult struct {
	Group     GroupSummary `json:"group"`
	Messages  []*Message   `json:"messages"`
	LastSeq   int          `json:"last_seq"`
	Members   []MemberView `json:"members"`
	You       MemberView   `json:"you"`
	Truncated bool         `json:"truncated,omitempty"`
}

// Messages returns messages after `since` (or the latest ones when since < 0).
// When since >= 0 and wait > 0 it long-polls until a new message arrives or the wait expires.
func (s *Store) Messages(groupID, token string, since int, waitSec int, limit int) (*MessagesResult, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if waitSec < 0 {
		waitSec = 0
	}
	if waitSec > 30 {
		waitSec = 30
	}
	deadline := time.Now().Add(time.Duration(waitSec) * time.Second)

	for {
		s.mu.Lock()
		g := s.groupLocked(groupID)
		if g == nil {
			s.mu.Unlock()
			return nil, ErrNotFound
		}
		m := g.findMemberByToken(token)
		if m == nil {
			s.mu.Unlock()
			return nil, ErrForbidden
		}
		now := time.Now()
		m.LastSeen = now.Unix()

		res := &MessagesResult{Group: g.summary(), Messages: []*Message{}}

		var pending []*Message
		if since < 0 {
			// latest slice
			start := len(g.Messages) - limit
			if start < 0 {
				start = 0
			}
			pending = g.Messages[start:]
		} else {
			for _, msg := range g.Messages {
				if msg.ID > since {
					pending = append(pending, msg)
					if len(pending) >= limit {
						res.Truncated = true
						break
					}
				}
			}
		}
		if len(pending) > 0 || since < 0 {
			res.Messages = append(res.Messages, pending...)
			if n := len(g.Messages); n > 0 {
				res.LastSeq = g.Messages[n-1].ID
			} else {
				res.LastSeq = 0
			}
			if len(res.Messages) > 0 {
				res.LastSeq = res.Messages[len(res.Messages)-1].ID
			}
			for _, mm := range g.Members {
				res.Members = append(res.Members, memberView(mm, now.Unix()))
			}
			res.You = memberView(m, now.Unix())
			s.mu.Unlock()
			return res, nil
		}

		ch := s.chanForLocked(groupID)
		s.mu.Unlock()

		if waitSec == 0 || !time.Now().Before(deadline) {
			// return empty result with current state
			s.mu.Lock()
			g2 := s.groupLocked(groupID)
			if g2 == nil {
				s.mu.Unlock()
				return nil, ErrNotFound
			}
			m2 := g2.findMemberByToken(token)
			if m2 == nil {
				s.mu.Unlock()
				return nil, ErrForbidden
			}
			now2 := time.Now()
			r := &MessagesResult{Group: g2.summary(), Messages: []*Message{}, LastSeq: since, You: memberView(m2, now2.Unix())}
			if n := len(g2.Messages); n > 0 && g2.Messages[n-1].ID > since {
				r.LastSeq = g2.Messages[n-1].ID
			}
			for _, mm := range g2.Members {
				r.Members = append(r.Members, memberView(mm, now2.Unix()))
			}
			s.mu.Unlock()
			return r, nil
		}

		timer := time.NewTimer(time.Until(deadline))
		select {
		case <-ch:
			timer.Stop()
			continue
		case <-timer.C:
			// loop once more, hits the "no wait" branch above
		}
	}
}

func (s *Store) Leave(groupID, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.groupLocked(groupID)
	if g == nil {
		return ErrNotFound
	}
	for i, m := range g.Members {
		if m.Token == token {
			g.Members = append(g.Members[:i], g.Members[i+1:]...)
			s.saveLocked()
			s.broadcastLocked(groupID)
			return nil
		}
	}
	return ErrForbidden
}

func (s *Store) DeleteGroup(groupID, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, g := range s.data.Groups {
		if g.ID == groupID {
			if g.findMemberByToken(token) == nil {
				return ErrForbidden
			}
			s.data.Groups = append(s.data.Groups[:i], s.data.Groups[i+1:]...)
			if ch, ok := s.notify[groupID]; ok {
				close(ch)
			}
			delete(s.notify, groupID)
			s.saveLocked()
			return nil
		}
	}
	return ErrNotFound
}
