package sysusers

import (
	"reflect"
	"strings"
	"testing"
)

const etcFile = `root:x:0:0:root:/root:/bin/bash
daemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin
www-data:x:33:33:www-data:/var/www:/usr/sbin/nologin
postgres:x:110:118:PostgreSQL administrator:/var/lib/postgresql:/bin/bash
# local accounts
alice:x:1000:1000:Alice,,,:/home/alice:/bin/bash

deploy:x:1001:1001::/home/deploy:/usr/bin/zsh
locked:x:1002:1002::/home/locked:/bin/false
nobody:x:65534:65534:nobody:/nonexistent:/bin/sh
`

func TestMappable(t *testing.T) {
	users, err := parse(strings.NewReader(etcFile))
	if err != nil {
		t.Fatalf("parse() error = %v", err)
	}
	if len(users) != 8 {
		t.Fatalf("parse() returned %d users, want 8", len(users))
	}

	var names []string
	for _, u := range mappable(users) {
		names = append(names, u.Name)
	}
	want := []string{"root", "alice", "deploy"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("mappable() = %v, want %v", names, want)
	}
}

func TestParseFields(t *testing.T) {
	users, err := parse(strings.NewReader("alice:x:1000:1001:Alice:/home/alice:/bin/bash\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := User{Name: "alice", UID: 1000, GID: 1001, Home: "/home/alice", Shell: "/bin/bash"}
	if users[0] != want {
		t.Errorf("parse() = %+v, want %+v", users[0], want)
	}
}

func TestParseRejectsMalformed(t *testing.T) {
	for name, input := range map[string]string{
		"missing fields": "alice:x:1000:1000\n",
		"bad uid":        "alice:x:one:1000::/home/alice:/bin/bash\n",
		"bad gid":        "alice:x:1000:one::/home/alice:/bin/bash\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parse(strings.NewReader(input)); err == nil {
				t.Error("parse() accepted malformed input")
			}
		})
	}
}
