// Package catalogue reads the app catalogue: ready-made Compose projects,
// such as WordPress or Gitea, described in a catalogue.json beside their
// Compose files, by default in the public KortzLab/kageos-catalogue
// repository.
package catalogue

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultURL is where the catalogue is read from unless configured.
const DefaultURL = "https://raw.githubusercontent.com/KortzLab/kageos-catalogue/main"

// Variable is a setting an app needs.
type Variable struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Default string `json:"default,omitempty"`
	// Generate is "password" or "secret" for values KageOS makes up.
	Generate string `json:"generate,omitempty"`
}

// Port is an app's main port.
type Port struct {
	Variable string `json:"variable"`
	Default  int    `json:"default"`
	Label    string `json:"label"`
	// Local ports are bound to 127.0.0.1 by the template.
	Local bool `json:"local,omitempty"`
}

// App is one catalogue entry.
type App struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Website     string     `json:"website"`
	Category    string     `json:"category"`
	Compose     string     `json:"compose"`
	Port        Port       `json:"port"`
	Variables   []Variable `json:"variables"`
	Notes       string     `json:"notes"`
}

// Catalogue reads the catalogue from URL.
type Catalogue struct {
	URL    string
	Client *http.Client
}

var (
	idPattern       = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	variablePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	composePath     = regexp.MustCompile(`^apps/[a-z0-9][a-z0-9-]*/compose\.yaml$`)
)

// ErrNotFound means the catalogue has no such app.
var ErrNotFound = errors.New("the catalogue has no such app")

func (c *Catalogue) get(ctx context.Context, name string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.URL, "/")+"/"+name, nil)
	if err != nil {
		return nil, err
	}
	client := c.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach the app catalogue: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // read fully below
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the app catalogue answered %s for %s", resp.Status, name)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

// Apps returns the catalogue's apps, leaving out entries that are not
// well formed.
func (c *Catalogue) Apps(ctx context.Context) ([]App, error) {
	data, err := c.get(ctx, "catalogue.json")
	if err != nil {
		return nil, err
	}
	var doc struct {
		Version int   `json:"version"`
		Apps    []App `json:"apps"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("the app catalogue is not valid: %w", err)
	}
	if doc.Version != 1 {
		return nil, fmt.Errorf("the app catalogue has version %d; this KageOS reads version 1", doc.Version)
	}
	apps := make([]App, 0, len(doc.Apps))
	for _, a := range doc.Apps {
		if valid(a) {
			if a.Variables == nil {
				a.Variables = []Variable{}
			}
			apps = append(apps, a)
		}
	}
	return apps, nil
}

func valid(a App) bool {
	if !idPattern.MatchString(a.ID) || a.Name == "" || !composePath.MatchString(a.Compose) || path.Clean(a.Compose) != a.Compose {
		return false
	}
	if !variablePattern.MatchString(a.Port.Variable) || a.Port.Default < 1 || a.Port.Default > 65535 {
		return false
	}
	for _, v := range a.Variables {
		if !variablePattern.MatchString(v.Name) || (v.Generate != "" && v.Generate != "password" && v.Generate != "secret") {
			return false
		}
	}
	return true
}

// App returns one app and its Compose file.
func (c *Catalogue) App(ctx context.Context, id string) (App, string, error) {
	apps, err := c.Apps(ctx)
	if err != nil {
		return App{}, "", err
	}
	for _, a := range apps {
		if a.ID == id {
			data, err := c.get(ctx, a.Compose)
			if err != nil {
				return App{}, "", err
			}
			return a, string(data), nil
		}
	}
	return App{}, "", ErrNotFound
}

// Env returns the .env file for an app: the port and every variable, from
// values where given, else the default, else generated. Values may not
// contain line breaks.
func Env(a App, port int, values map[string]string) (string, error) {
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("the port must be between 1 and 65535")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s=%s\n", a.Port.Variable, strconv.Itoa(port))
	for _, v := range a.Variables {
		value := strings.TrimSpace(values[v.Name])
		if strings.ContainsAny(value, "\r\n") {
			return "", fmt.Errorf("%s may not contain line breaks", v.Label)
		}
		if value == "" {
			value = v.Default
		}
		if value == "" && v.Generate != "" {
			value = generate(v.Generate)
		}
		fmt.Fprintf(&b, "%s=%s\n", v.Name, value)
	}
	return b.String(), nil
}

// generate makes a password of 24 letters and digits, or a 32-byte secret
// in base64, from the system's random source.
func generate(kind string) string {
	if kind == "secret" {
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	const letters = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	return randomFrom(letters, 24)
}

func randomFrom(alphabet string, n int) string {
	out := make([]byte, n)
	buf := make([]byte, 1)
	for i := range out {
		for {
			_, _ = rand.Read(buf)
			// Reject values that would bias the choice.
			if int(buf[0]) < 256-256%len(alphabet) {
				out[i] = alphabet[int(buf[0])%len(alphabet)]
				break
			}
		}
	}
	return string(out)
}
