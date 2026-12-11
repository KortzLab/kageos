// Package sysusers reads the local Linux user accounts that panel accounts
// can be mapped to.
package sysusers

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
)

// User is one entry of /etc/passwd.
type User struct {
	Name  string
	UID   int
	GID   int
	Home  string
	Shell string
}

// ErrNotFound means no user of that name exists in /etc/passwd.
var ErrNotFound = errors.New("no such user")

// Lookup returns the /etc/passwd entry of the named user.
func Lookup(name string) (User, error) {
	users, err := readPasswd()
	if err != nil {
		return User{}, err
	}
	for _, u := range users {
		if u.Name == name {
			return u, nil
		}
	}
	return User{}, fmt.Errorf("%w: %s", ErrNotFound, name)
}

// All returns every entry of /etc/passwd.
func All() ([]User, error) {
	return readPasswd()
}

// Mappable returns root and the regular users of this machine: UID 1000
// or above, excluding nobody, with a login shell. Service accounts are left
// out because nobody should run a terminal as them.
func Mappable() ([]User, error) {
	users, err := readPasswd()
	if err != nil {
		return nil, err
	}
	return mappable(users), nil
}

func readPasswd() ([]User, error) {
	f, err := os.Open("/etc/passwd")
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // read-only
	users, err := parse(f)
	if err != nil {
		return nil, fmt.Errorf("read /etc/passwd: %w", err)
	}
	return users, nil
}

func parse(r io.Reader) ([]User, error) {
	var users []User
	sc := bufio.NewScanner(r)
	for line := 1; sc.Scan(); line++ {
		text := sc.Text()
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		fields := strings.Split(text, ":")
		if len(fields) != 7 {
			return nil, fmt.Errorf("line %d: want 7 fields, got %d", line, len(fields))
		}
		uid, err := strconv.Atoi(fields[2])
		if err != nil {
			return nil, fmt.Errorf("line %d: uid: %w", line, err)
		}
		gid, err := strconv.Atoi(fields[3])
		if err != nil {
			return nil, fmt.Errorf("line %d: gid: %w", line, err)
		}
		users = append(users, User{Name: fields[0], UID: uid, GID: gid, Home: fields[5], Shell: fields[6]})
	}
	return users, sc.Err()
}

const nobodyUID = 65534

func mappable(users []User) []User {
	var out []User
	for _, u := range users {
		switch base := path.Base(u.Shell); {
		case u.Shell == "" || base == "nologin" || base == "false":
		case u.UID == 0 || (u.UID >= 1000 && u.UID != nobodyUID):
			out = append(out, u)
		}
	}
	return out
}
