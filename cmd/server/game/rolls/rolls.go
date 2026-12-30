// Package rolls makes the rolls a reload must give back unchanged: a rock
// face, a rough gem's cut, a geode cracked, a shellfish opened. Each is
// seeded from a server secret, the character and what's being rolled, so
// saving, trying and reloading brings the same result, the next face or gem
// still differs, and a public save can't be used to work one out.
//
// A face is keyed by its seam, the day and how many faces were worked there
// that day (types.Limits.Seams, kept with the save). A gem, geode or
// shellfish is keyed by its item id and how many of that id this character
// has rolled before (types.Limits.Rolled): two identical rough gems cut one
// after the other get the first and second roll of their id, whichever one
// goes on the wheel, and cutting other gems in between changes neither.
package rolls

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	mrand "math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"pubkey-quest/types"
)

// SecretPath is where the server keeps its roll secret (gitignored data/,
// which deploys keep). It's made on first use.
var SecretPath = "data/roll-secret"

var (
	secretMu  sync.Mutex
	secretKey []byte
)

// SetSecret replaces the secret (tests).
func SetSecret(b []byte) {
	secretMu.Lock()
	defer secretMu.Unlock()
	secretKey = append([]byte(nil), b...)
}

// secret is the server's roll secret: read from SecretPath, or made and
// written there. Under go test it's a fixed key and nothing touches the disk.
func secret() []byte {
	secretMu.Lock()
	defer secretMu.Unlock()
	if secretKey != nil {
		return secretKey
	}
	if testing.Testing() {
		secretKey = []byte("pubkey-quest test roll secret")
		return secretKey
	}
	if raw, err := os.ReadFile(SecretPath); err == nil {
		if b, err := hex.DecodeString(strings.TrimSpace(string(raw))); err == nil && len(b) >= 16 {
			secretKey = b
			return secretKey
		}
		log.Printf("⚠️ %s isn't a roll secret; making a new one", SecretPath)
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		log.Printf("❌ roll secret: %v", err)
	}
	secretKey = b
	if err := os.MkdirAll(filepath.Dir(SecretPath), 0o755); err == nil {
		err = os.WriteFile(SecretPath, []byte(hex.EncodeToString(b)+"\n"), 0o600)
		if err != nil {
			log.Printf("⚠️ roll secret not saved (%v): rolls change at the next restart", err)
		} else {
			log.Printf("✅ made a new roll secret at %s", SecretPath)
		}
	}
	return secretKey
}

// For is a source seeded by the secret, the character (npub) and the parts
// that name the roll.
func For(npub string, parts ...any) *mrand.Rand {
	mac := hmac.New(sha256.New, secret())
	mac.Write([]byte(npub))
	for _, p := range parts {
		mac.Write([]byte{0})
		fmt.Fprint(mac, p)
	}
	sum := mac.Sum(nil)
	return mrand.New(mrand.NewSource(int64(binary.BigEndian.Uint64(sum[:8]))))
}

// Face is the source for a rock face: the faces already worked at the seam
// today pick which one it is. how ("quick", "veins") keeps the two ways of
// working a face apart.
func Face(state *types.SaveFile, seamID, how string) *mrand.Rand {
	worked := 0
	if d, ok := state.Lim().Seams[seamID]; ok && d.Day == state.CurrentDay {
		worked = d.Worked
	}
	return For(state.InternalNpub, "face", seamID, state.CurrentDay, worked, how)
}

// Next is the source for the next roll of an item id (a rough gem cut, a
// geode cracked, a shellfish opened). It doesn't count it: call Used once
// the item is gone, so a refusal (no room, no gold) leaves the same roll
// waiting.
func Next(state *types.SaveFile, itemID string) *mrand.Rand {
	return For(state.InternalNpub, "item", itemID, state.Lim().Rolled[itemID])
}

// Used counts a roll of an item id as made.
func Used(state *types.SaveFile, itemID string) {
	l := state.Lim()
	if l.Rolled == nil {
		l.Rolled = map[string]int{}
	}
	l.Rolled[itemID]++
}
