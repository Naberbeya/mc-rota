// Package supa Supabase Auth, PostgREST ve Realtime için küçük bir istemcidir.
// Ajan backend'e yalnızca dışarıya doğru HTTPS ve WebSocket bağlantısı açar.
package supa

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Client struct {
	URL     string
	AnonKey string
	HTTP    *http.Client

	mu        sync.Mutex
	access    string
	refresh   string
	expiresAt time.Time
	userID    string

	// OnSession yeni bir refresh token alındığında çağrılır (diske kaydetmek için).
	OnSession func(userID, refreshToken string)
	// OnToken yeni erişim jetonu alındığında çağrılır (Realtime'a iletmek için).
	OnToken func(access string)
}

func New(baseURL, anonKey string) *Client {
	return &Client{URL: strings.TrimRight(baseURL, "/"), AnonKey: anonKey, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

// Error PostgREST / Auth hatası. Message RPC'lerde raise edilen koddur (ör. "lease_held").
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

// Is hata mesajının verilen koda eşit olup olmadığını kontrol eder.
func Is(err error, code string) bool {
	e, ok := err.(*Error)
	return ok && e.Message == code
}

type tokenResp struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	User         struct {
		ID string `json:"id"`
	} `json:"user"`
}

func (c *Client) token(ctx context.Context, grant string, body any) error {
	var tr tokenResp
	if err := c.do(ctx, "POST", "/auth/v1/token?grant_type="+grant, body, &tr, false); err != nil {
		return err
	}
	c.mu.Lock()
	c.access, c.refresh, c.userID = tr.AccessToken, tr.RefreshToken, tr.User.ID
	c.expiresAt = time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	onSession, onToken := c.OnSession, c.OnToken
	c.mu.Unlock()
	if onSession != nil {
		onSession(tr.User.ID, tr.RefreshToken)
	}
	if onToken != nil {
		onToken(tr.AccessToken)
	}
	return nil
}

func (c *Client) SignIn(ctx context.Context, email, password string) error {
	return c.token(ctx, "password", map[string]string{"email": email, "password": password})
}

func (c *Client) Resume(ctx context.Context, refreshToken string) error {
	return c.token(ctx, "refresh_token", map[string]string{"refresh_token": refreshToken})
}

// SetOnToken yenilenen erişim jetonunu alacak fonksiyonu ayarlar.
func (c *Client) SetOnToken(f func(access string)) {
	c.mu.Lock()
	c.OnToken = f
	c.mu.Unlock()
}

func (c *Client) UserID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.userID
}

// AccessToken geçerli erişim jetonunu döndürür; süresi yaklaşmışsa yeniler.
func (c *Client) AccessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	access, refresh, exp := c.access, c.refresh, c.expiresAt
	c.mu.Unlock()
	if access != "" && time.Until(exp) > 60*time.Second {
		return access, nil
	}
	if refresh == "" {
		return "", fmt.Errorf("oturum yok")
	}
	if err := c.Resume(ctx, refresh); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.access, nil
}

func (c *Client) do(ctx context.Context, method, path string, body, out any, auth bool, headers ...string) error {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.URL+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("apikey", c.AnonKey)
	req.Header.Set("Content-Type", "application/json")
	if auth {
		tok, err := c.AccessToken(ctx)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		var e struct {
			Message          string `json:"message"`
			Msg              string `json:"msg"`
			ErrorDescription string `json:"error_description"`
		}
		_ = json.Unmarshal(raw, &e)
		msg := e.Message
		if msg == "" {
			msg = e.Msg
		}
		if msg == "" {
			msg = e.ErrorDescription
		}
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", res.StatusCode)
		}
		return &Error{Status: res.StatusCode, Message: msg}
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// Select GET /rest/v1/<table>?<query>
func (c *Client) Select(ctx context.Context, table, query string, out any) error {
	return c.do(ctx, "GET", "/rest/v1/"+table+"?"+query, nil, out, true)
}

// Insert satır ekler; out verilirse eklenen satırlar döner.
func (c *Client) Insert(ctx context.Context, table string, row, out any) error {
	pref := "return=minimal"
	if out != nil {
		pref = "return=representation"
	}
	return c.do(ctx, "POST", "/rest/v1/"+table, row, out, true, "Prefer", pref)
}

// Update filtreye uyan satırları günceller.
func (c *Client) Update(ctx context.Context, table, filter string, patch any) error {
	return c.do(ctx, "PATCH", "/rest/v1/"+table+"?"+filter, patch, nil, true, "Prefer", "return=minimal")
}

func (c *Client) Delete(ctx context.Context, table, filter string) error {
	return c.do(ctx, "DELETE", "/rest/v1/"+table+"?"+filter, nil, nil, true)
}

// RPC bir Postgres fonksiyonunu çağırır.
func (c *Client) RPC(ctx context.Context, fn string, args, out any) error {
	if args == nil {
		args = map[string]any{}
	}
	return c.do(ctx, "POST", "/rest/v1/rpc/"+fn, args, out, true)
}

// AnonRPC oturum açmadan (anon anahtarla) bir Postgres fonksiyonunu çağırır.
func (c *Client) AnonRPC(ctx context.Context, fn string, args, out any) error {
	return c.do(ctx, "POST", "/rest/v1/rpc/"+fn, args, out, false)
}

// Q PostgREST filtre değeri için kaçış yapar.
func Q(v string) string { return url.QueryEscape(v) }
