package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"sync"
	"time"
)

// This file remembers, for a few minutes, that a password was already verified.
//
// A protected page asks for the credentials of every request, and so of every
// file a site is made of: at one bcrypt comparison each, a page of twenty files
// would cost a second of CPU per visit. Only the comparison is spared. The
// accounts are read from the database every time, and the stored hash is part of
// the key: an account deleted or a password replaced takes effect on the next
// request, without anything to invalidate here.

const (
	// pageLoginTTL is how long a verification holds, counted from the
	// verification itself: using it does not extend it.
	pageLoginTTL = 5 * time.Minute
	// maxPageLogins bounds the memory, not the visitors: past it a login is
	// simply compared again.
	maxPageLogins = 1024
)

// pageLoginKey stands for one account, its current hash and one password.
type pageLoginKey [sha256.Size]byte

// pageLogins holds the verifications that succeeded, and when each expires.
//
// What sits in memory is an HMAC under a secret drawn at startup — neither a
// password nor a fast hash of one, which a memory dump would let someone attack
// offline without ever meeting bcrypt.
type pageLogins struct {
	secret [32]byte
	mu     sync.Mutex
	until  map[pageLoginKey]time.Time
}

// verifiedPageLogins is the one instance /f/ reads, empty at every start.
var verifiedPageLogins = newPageLogins()

func newPageLogins() *pageLogins {
	logins := &pageLogins{until: map[pageLoginKey]time.Time{}}
	// Never fails: crypto/rand ends the process rather than return an error.
	_, _ = rand.Read(logins.secret[:])
	return logins
}

// key computes what a verification is stored under. The zero bytes keep two
// different triples from reading as the same one: neither an id nor a bcrypt
// hash holds any, and the password, which may, comes last.
func (l *pageLogins) key(accountId, hash, pass string) pageLoginKey {
	mac := hmac.New(sha256.New, l.secret[:])
	for _, part := range []string{accountId, "\x00", hash, "\x00", pass} {
		mac.Write([]byte(part))
	}
	return pageLoginKey(mac.Sum(nil))
}

// holds reports whether a verification is still good at now.
func (l *pageLogins) holds(key pageLoginKey, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	until, ok := l.until[key]
	return ok && now.Before(until)
}

// remember keeps a verification that just succeeded. Expired ones are dropped
// first; a table still full after that is left as it is.
func (l *pageLogins) remember(key pageLoginKey, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for other, until := range l.until {
		if !now.Before(until) {
			delete(l.until, other)
		}
	}
	if len(l.until) < maxPageLogins {
		l.until[key] = now.Add(pageLoginTTL)
	}
}
