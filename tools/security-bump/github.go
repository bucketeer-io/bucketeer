package main

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string { return e.message }

func hasStatus(err error, statuses ...int) bool {
	var failed *apiError
	if errors.As(err, &failed) {
		for _, status := range statuses {
			if failed.status == status {
				return true
			}
		}
	}
	return false
}

// client calls the GitHub API with one token.
type client struct {
	url, token string
}

var httpClient = &http.Client{Timeout: 30 * time.Second}

// retryDelay is the wait before a failed read is tried again.
var retryDelay = 2 * time.Second

func (c client) get(path string, out any) error {
	var err error
	for try := 0; try < 3; try++ {
		if try > 0 {
			time.Sleep(retryDelay)
		}
		err = c.send(http.MethodGet, path, nil, out)
		var failed *apiError
		if err == nil || errors.As(err, &failed) && failed.status < 500 {
			return err
		}
	}
	return err
}

func (c client) send(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, c.url+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", "security-bump")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var reply struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &reply)
		return &apiError{resp.StatusCode, fmt.Sprintf("%s %s: HTTP %d %s", method, path, resp.StatusCode, reply.Message)}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

func (c client) graphql(query string, variables map[string]any, out any) error {
	reply := struct {
		Data   any
		Errors []struct{ Message string }
	}{Data: out}
	if err := c.send(http.MethodPost, "/graphql", map[string]any{"query": query, "variables": variables}, &reply); err != nil {
		return err
	}
	if len(reply.Errors) > 0 {
		return errors.New(reply.Errors[0].Message)
	}
	return nil
}

type repository struct {
	NodeID        string `json:"node_id"`
	Name          string `json:"name"`
	FullName      string `json:"full_name"`
	Private       bool   `json:"private"`
	Archived      bool   `json:"archived"`
	DefaultBranch string `json:"default_branch"`
}

// access gives out the repositories to look at, and a client for each.
type access interface {
	repositories() ([]repository, error)
	client(repo repository, permissions map[string]string) (client, error)
}

// app is the release app. Every token it gives out is limited to one
// repository, except the one that lists the installed repositories, which can
// only read their metadata.
type app struct {
	url, id      string
	key          *rsa.PrivateKey
	installation int64
}

func newApp(url, id, privateKey string) (*app, error) {
	block, _ := pem.Decode([]byte(strings.ReplaceAll(privateKey, `\n`, "\n")))
	if block == nil {
		return nil, errors.New("APP_PRIVATE_KEY is not a PEM key")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, errors.New("APP_PRIVATE_KEY cannot be parsed")
		}
		var ok bool
		if key, ok = parsed.(*rsa.PrivateKey); !ok {
			return nil, errors.New("APP_PRIVATE_KEY is not an RSA key")
		}
	}
	a := &app{url: url, id: id, key: key}
	auth, err := a.asApp()
	if err != nil {
		return nil, err
	}
	var installation struct {
		ID          int64             `json:"id"`
		Permissions map[string]string `json:"permissions"`
	}
	if err := auth.get("/orgs/"+owner+"/installation", &installation); err != nil {
		return nil, err
	}
	a.installation = installation.ID
	return a, nil
}

// asApp is a client with a short-lived JWT of the app itself.
func (a *app) asApp() (client, error) {
	now := time.Now()
	claims, err := json.Marshal(map[string]any{
		"iat": now.Add(-time.Minute).Unix(),
		"exp": now.Add(8 * time.Minute).Unix(),
		"iss": a.id,
	})
	if err != nil {
		return client{}, err
	}
	encode := base64.RawURLEncoding.EncodeToString
	unsigned := encode([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + encode(claims)
	digest := sha256.Sum256([]byte(unsigned))
	signature, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, digest[:])
	if err != nil {
		return client{}, err
	}
	return client{a.url, unsigned + "." + encode(signature)}, nil
}

func (a *app) mint(request map[string]any) (client, error) {
	auth, err := a.asApp()
	if err != nil {
		return client{}, err
	}
	var reply struct {
		Token string `json:"token"`
	}
	path := fmt.Sprintf("/app/installations/%d/access_tokens", a.installation)
	if err := auth.send(http.MethodPost, path, request, &reply); err != nil {
		return client{}, err
	}
	return client{a.url, reply.Token}, nil
}

func (a *app) client(repo repository, permissions map[string]string) (client, error) {
	return a.mint(map[string]any{"repositories": []string{repo.Name}, "permissions": permissions})
}

func (a *app) repositories() ([]repository, error) {
	c, err := a.mint(map[string]any{"permissions": map[string]string{"metadata": "read"}})
	if err != nil {
		return nil, err
	}
	return pages(func(page int) ([]repository, error) {
		var reply struct {
			Repositories []repository `json:"repositories"`
		}
		err := c.get(fmt.Sprintf("/installation/repositories?per_page=100&page=%d", page), &reply)
		return reply.Repositories, err
	})
}

// person is the token of whoever runs the tool by hand, which can only be
// used for a dry run. It sees the repositories of the organization, not the
// ones the app is installed on.
type person struct {
	url, token string
}

func (p person) client(repository, map[string]string) (client, error) {
	return client{p.url, p.token}, nil
}

func (p person) repositories() ([]repository, error) {
	return pages(func(page int) ([]repository, error) {
		var repos []repository
		err := client{p.url, p.token}.get(fmt.Sprintf("/orgs/%s/repos?per_page=100&page=%d", owner, page), &repos)
		return repos, err
	})
}

func pages[T any](load func(page int) ([]T, error)) ([]T, error) {
	var all []T
	for page := 1; ; page++ {
		items, err := load(page)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if len(items) < 100 {
			return all, nil
		}
	}
}
