package main

import (
	"fmt"
	"testing"
	"time"
)

// What the cache is worth over HTTP — one comparison per visit, and none of the
// changes it could hide — is in pagestatic_test.go. Here are its own bounds.

func TestPageLogins_HoldForAFixedTime(t *testing.T) {
	logins := newPageLogins()
	now := time.Now()
	key := logins.key("account", "hash", "password")

	if logins.holds(key, now) {
		t.Fatal("an empty cache holds a login")
	}
	logins.remember(key, now)
	// Asked for all along the way: using a login must not extend it.
	for elapsed := time.Duration(0); elapsed < pageLoginTTL; elapsed += time.Minute {
		if !logins.holds(key, now.Add(elapsed)) {
			t.Errorf("the login is gone after %s", elapsed)
		}
	}
	if logins.holds(key, now.Add(pageLoginTTL)) {
		t.Errorf("the login still holds after %s", pageLoginTTL)
	}
}

func TestPageLogins_KeyTellsEveryPartApart(t *testing.T) {
	logins := newPageLogins()
	key := logins.key("account", "hash", "password")
	for label, other := range map[string]pageLoginKey{
		"another account":  logins.key("other", "hash", "password"),
		"another hash":     logins.key("account", "other", "password"),
		"another password": logins.key("account", "hash", "other"),
		"a shifted border": logins.key("account", "has", "hpassword"),
		"another process":  newPageLogins().key("account", "hash", "password"),
	} {
		if other == key {
			t.Errorf("%s has the same key", label)
		}
	}
}

func TestPageLogins_AreBounded(t *testing.T) {
	logins := newPageLogins()
	now := time.Now()
	for i := range maxPageLogins {
		logins.remember(logins.key("account", "hash", fmt.Sprint(i)), now)
	}

	late := logins.key("account", "hash", "late")
	logins.remember(late, now)
	if len(logins.until) != maxPageLogins || logins.holds(late, now) {
		t.Errorf("a full table took a login: %d entries", len(logins.until))
	}

	// Once they expire, the next insertion clears them.
	after := now.Add(pageLoginTTL)
	logins.remember(late, after)
	if len(logins.until) != 1 || !logins.holds(late, after) {
		t.Errorf("%d entries after everything expired, want the new one alone", len(logins.until))
	}
}
