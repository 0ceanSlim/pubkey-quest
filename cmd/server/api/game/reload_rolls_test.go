package game

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	serverdb "pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/gameutil"
	"pubkey-quest/cmd/server/game/inventory"
	"pubkey-quest/cmd/server/game/poi"
	"pubkey-quest/cmd/server/session"
	"pubkey-quest/types"
)

// Rock faces, cuts, geodes and pearls are seeded (game/rolls): saving, trying
// and reloading gives the same result, so a reload can't fish for a better one.

// keep is a kept save: the save as JSON, as it's written to disk.
func keep(t *testing.T, sess *session.GameSession) []byte {
	t.Helper()
	b, err := json.Marshal(sess.SaveData)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// reload brings a kept save back into the session, with nothing in memory.
func reload(t *testing.T, sess *session.GameSession, kept []byte) {
	t.Helper()
	var s types.SaveFile
	if err := json.Unmarshal(kept, &s); err != nil {
		t.Fatal(err)
	}
	s.InternalNpub = sess.SaveData.InternalNpub
	sess.SaveData = s
	sess.MineSession = nil
}

func ironveinSession(t *testing.T) *session.GameSession {
	t.Helper()
	sess := wharfSession(t, "pick-miners")
	sess.SaveData.InternalNpub = "npub_test"
	sess.SaveData.HP = 999 // a cave-in mustn't end the test
	seam, err := serverdb.GetPOIByID("ironvein-seam")
	if err != nil {
		t.Fatal(err)
	}
	sess.ActivePOI = &poi.Session{POIID: seam.ID, Title: seam.Name, Nodes: seam.Nodes, CurrentNode: "face"}
	return sess
}

// The quick roll: the same three faces after a reload, and not three alike.
func TestAQuickFaceIsTheSameAfterAReload(t *testing.T) {
	sess := ironveinSession(t)
	p := poiMining{sess}
	seam := p.Seam(*mustSeam(t))
	kept := keep(t, sess)
	faces := func() []string {
		var out []string
		for range 3 {
			out = append(out, strings.Join(p.Quick("face", seam).Lines, " "))
		}
		return out
	}
	first := faces()
	reload(t, sess, kept)
	again := faces()
	for i := range first {
		if first[i] != again[i] {
			t.Errorf("face %d after a reload:\n  %s\n  %s", i+1, first[i], again[i])
		}
	}
	if first[0] == first[1] && first[1] == first[2] {
		t.Errorf("three faces came out alike: %q", first[0])
	}
}

// workFace begins at the Ironvein face and strikes every cell in turn until
// the face ends, and says what it gave and how it looked at the end.
func workFace(t *testing.T, sess *session.GameSession) string {
	t.Helper()
	r := fishAction(t, sess, "mine_begin", map[string]any{"node": "face"})
	if !r.Success || sess.MineSession == nil {
		t.Fatalf("mine_begin: %s", r.Message)
	}
	ms := sess.MineSession
	var log []string
	for cell := 0; cell < ms.W*ms.H && sess.MineSession != nil; cell++ {
		r = fishAction(t, sess, "mine_act", map[string]any{"session_id": ms.ID, "version": float64(ms.Version), "act": "strike", "cell": float64(cell)})
		log = append(log, r.Message)
	}
	v := ms.View(itemDisplayName)
	delete(v, "session_id") // a fresh id each time
	view, _ := json.Marshal(v)
	inv, _ := json.Marshal(sess.SaveData.Inventory["general_slots"])
	return fmt.Sprintf("gained %d\n%s\n%s\n%s", ms.Gained, strings.Join(log, "\n"), view, inv)
}

// A Veins face is laid out the same after a reload; the next face and the
// next day's face are different rock.
func TestAVeinsFaceIsTheSameAfterAReload(t *testing.T) {
	sess := ironveinSession(t)
	kept := keep(t, sess)
	first := workFace(t, sess)
	reload(t, sess, kept)
	if again := workFace(t, sess); again != first {
		t.Fatalf("the face changed after a reload:\n%s\n---\n%s", first, again)
	}
	if next := workFace(t, sess); next == first {
		t.Error("the second face of the day was the first one again")
	}
	reload(t, sess, kept)
	sess.SaveData.CurrentDay++
	if tomorrow := workFace(t, sess); tomorrow == first {
		t.Error("the next day's face was the same rock")
	}

	// Sizing up a face and walking away doesn't lay it out again.
	reload(t, sess, kept)
	fishAction(t, sess, "mine_begin", map[string]any{"node": "face"})
	fishAction(t, sess, "wait", map[string]any{"minutes": float64(5)})
	sess.SaveData.TimeOfDay = 720
	if again := workFace(t, sess); again != first {
		t.Error("beginning a face and leaving it changed the rock")
	}
}

// cutAll cuts every rough gem of an id and lists the qualities in order.
func cutAll(t *testing.T, sess *session.GameSession, rough string) []string {
	t.Helper()
	var out []string
	for gameutil.CountItem(&sess.SaveData, rough) > 0 {
		r := bench(t, sess, map[string]any{"op": "cut", "item_id": rough})
		if !r.Success {
			t.Fatalf("cut: %s", r.Message)
		}
		out = append(out, r.Data["jeweller_made"].(string))
	}
	return out
}

// A cut is the same after a reload. Identical rough gems take their id's
// first, second… cut in turn, and cutting another gem first changes neither.
func TestACutIsTheSameAfterAReload(t *testing.T) {
	rough := types.UncutGemID("garnet", "medium")
	sess := bazaarSession(t, carrying(rough, 6), carrying(types.UncutGemID("quartz", "tiny"), 1), carrying("gold-piece", 100000))
	sess.SaveData.InternalNpub = "npub_test"
	kept := keep(t, sess)

	first := cutAll(t, sess, rough)
	seen := map[string]bool{}
	for _, id := range first {
		seen[id] = true
	}
	if len(seen) < 2 {
		t.Errorf("six cuts all came out %v", first)
	}
	// The save keeps a count per rough gem id, never a quality.
	if r := sess.SaveData.Lim().Rolled; len(r) != 1 || r[rough] != 6 {
		t.Errorf("rolled counts %v, want %s: 6", r, rough)
	}

	reload(t, sess, kept)
	if again := cutAll(t, sess, rough); strings.Join(again, ",") != strings.Join(first, ",") {
		t.Errorf("after a reload: %v, before: %v", again, first)
	}

	reload(t, sess, kept)
	cutAll(t, sess, types.UncutGemID("quartz", "tiny"))
	if after := cutAll(t, sess, rough); strings.Join(after, ",") != strings.Join(first, ",") {
		t.Errorf("cutting a quartz first changed the garnets: %v, not %v", after, first)
	}

	// A different character gets different cuts.
	reload(t, sess, kept)
	sess.SaveData.InternalNpub = "npub_someone_else"
	if other := cutAll(t, sess, rough); strings.Join(other, ",") == strings.Join(first, ",") {
		t.Errorf("another character cut the same six: %v", other)
	}
}

// Geodes cracked and oysters shucked come out the same after a reload.
func TestGeodesAndPearlsAreTheSameAfterAReload(t *testing.T) {
	sess := wharfSession(t)
	state := &sess.SaveData
	state.InternalNpub = "npub_test"
	slots := []interface{}{carrying("pick-miners", 1), carrying(types.GeodeID, 3), carrying("dagger", 1), carrying("oyster", 40)}
	for range 12 {
		slots = append(slots, map[string]interface{}{"item": "", "quantity": 0})
	}
	state.Inventory["general_slots"] = slots
	kept := keep(t, sess)

	open := func() string {
		var out []string
		for range 3 {
			r, err := inventory.UseOn(&sess.SaveData, "pick-miners", inventory.SlotRef{Type: "general", Index: 1})
			if err != nil || !r.Success {
				t.Fatalf("crack: %+v %v", r, err)
			}
			out = append(out, r.Message)
		}
		for range 40 {
			r, err := inventory.UseOn(&sess.SaveData, "dagger", inventory.SlotRef{Type: "general", Index: 3})
			if err != nil || !r.Success {
				t.Fatalf("shuck: %+v %v", r, err)
			}
			out = append(out, r.Message)
		}
		return strings.Join(out, "\n")
	}
	first := open()
	if n := sess.SaveData.Lim().Rolled; n[types.GeodeID] != 3 || n["oyster"] != 40 {
		t.Errorf("rolled counts: %v", n)
	}
	reload(t, sess, kept)
	if again := open(); again != first {
		t.Errorf("after a reload:\n%s\n---\nbefore:\n%s", again, first)
	}
}
