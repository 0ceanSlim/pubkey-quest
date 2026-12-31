package game

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/0ceanslim/grain/client/core/tools"

	"pubkey-quest/cmd/server/durable"
	"pubkey-quest/cmd/server/game/gameutil"
	"pubkey-quest/cmd/server/session"
	"pubkey-quest/cmd/server/world"
	"pubkey-quest/types"
)

// Kept saves, the crash journal and the shared ground file are written in an
// order that keeps every item in one place whenever the server stops. These
// tests play a sequence, record the disk before every write (each point a
// stop could leave it at), and load every one of those states from scratch:
// the item is never counted more times than there are.

const orderSaveID = "save_515151"

var orderPlayers = map[string]string{
	"A": func() string { n, _ := tools.EncodePubkey(strings.Repeat("6a", 32)); return n }(),
	"B": func() string { n, _ := tools.EncodePubkey(strings.Repeat("6b", 32)); return n }(),
}

type diskFile struct {
	data []byte
	mod  time.Time
}

// orderRig is two players standing on the same spot, with their saves, the
// journals and the ground file under one folder.
type orderRig struct {
	t      *testing.T
	root   string
	item   string
	total  int
	states []map[string]diskFile
	fail   func(path string) bool
}

// pointAt sends saves, journals and the ground file to dir.
func pointAt(dir string) {
	session.SavesDirectory = filepath.Join(dir, "saves")
	session.JournalDir = filepath.Join(dir, "sessions")
	world.GroundFile = filepath.Join(dir, "ground.json")
}

func newOrderRig(t *testing.T, item string, qty int) *orderRig {
	t.Helper()
	bobSession(t) // database + test environment
	r := &orderRig{t: t, root: t.TempDir(), item: item, total: qty}
	oldSaves, oldJournals, oldGround, oldWorld := session.SavesDirectory, session.JournalDir, world.GroundFile, world.World
	pointAt(r.root)
	world.World = world.NewSharedGround()
	mgr := session.GetSessionManager()
	t.Cleanup(func() {
		durable.Hook = nil
		for _, npub := range orderPlayers {
			mgr.UnloadSession(npub, orderSaveID)
		}
		session.SavesDirectory, session.JournalDir, world.GroundFile, world.World = oldSaves, oldJournals, oldGround, oldWorld
	})
	for name, npub := range orderPlayers {
		mgr.UnloadSession(npub, orderSaveID)
		save := orderSave()
		if name == "A" {
			orderSlots(&save)[0] = map[string]interface{}{"item": item, "quantity": qty}
		}
		if err := session.WriteSaveFile(session.GetSavePath(npub, orderSaveID), &save); err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.LoadSession(npub, orderSaveID); err != nil {
			t.Fatalf("load %s: %v", name, err)
		}
	}
	durable.Hook = func(path string) error {
		r.states = append(r.states, r.capture())
		if r.fail != nil && r.fail(path) {
			return errors.New("no space left on device")
		}
		return nil
	}
	return r
}

func orderSave() types.SaveFile {
	slots := make([]interface{}, 4)
	for i := range slots {
		slots[i] = map[string]interface{}{"item": "", "quantity": 0}
	}
	return types.SaveFile{
		Race: "Human", Class: "Fighter", HP: 30, MaxHP: 30, Alignment: "True Neutral",
		Stats: map[string]interface{}{
			"strength": 14, "dexterity": 12, "constitution": 14,
			"intelligence": 10, "wisdom": 10, "charisma": 10,
		},
		Location: "goldenhaven", District: "center", TimeOfDay: 720, CurrentDay: 1,
		Inventory: map[string]interface{}{"general_slots": slots, "gear_slots": map[string]interface{}{}},
	}
}

func orderSlots(s *types.SaveFile) []interface{} {
	return s.Inventory["general_slots"].([]interface{})
}

func (r *orderRig) sess(name string) *session.GameSession {
	r.t.Helper()
	s, err := session.GetSessionManager().GetSession(orderPlayers[name], orderSaveID)
	if err != nil {
		r.t.Fatalf("%s isn't loaded: %v", name, err)
	}
	return s
}

// capture copies what's on disk now.
func (r *orderRig) capture() map[string]diskFile {
	out := map[string]diskFile{}
	filepath.Walk(r.root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || strings.HasSuffix(p, ".tmp") {
			return nil
		}
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			r.t.Fatal(rerr)
		}
		rel, _ := filepath.Rel(r.root, p)
		out[rel] = diskFile{data: data, mod: info.ModTime()}
		return nil
	})
	return out
}

// count is how many of the item there are in memory: packs, unsaved drops
// and the shared ground.
func (r *orderRig) count() int {
	n := 0
	for _, p := range world.World.Snapshot() {
		if p.Item == r.item {
			n += p.Quantity
		}
	}
	for name := range orderPlayers {
		s := r.sess(name)
		n += gameutil.CountItem(&s.SaveData, r.item)
		for _, p := range s.Ground.Snapshot() {
			if p.Item == r.item {
				n += p.Quantity
			}
		}
	}
	return n
}

// restart throws away everything in memory and loads it back from what's on
// disk now, the way the server starts after a stop.
func (r *orderRig) restart() {
	r.t.Helper()
	mgr := session.GetSessionManager()
	world.World = world.NewSharedGround()
	world.LoadWorldGround()
	for name, npub := range orderPlayers {
		mgr.UnloadSession(npub, orderSaveID)
		if _, err := mgr.LoadSession(npub, orderSaveID); err != nil {
			r.t.Fatalf("load %s: %v", name, err)
		}
	}
}

// slotOf is the general slot holding the item.
func slotOf(s *session.GameSession, item string) (int, int) {
	for i, raw := range orderSlots(&s.SaveData) {
		if m, ok := raw.(map[string]interface{}); ok && m["item"] == item {
			q, _ := m["quantity"].(int)
			if f, ok := m["quantity"].(float64); ok {
				q = int(f)
			}
			return i, q
		}
	}
	return -1, 0
}

func (r *orderRig) drop(name string, qty int) {
	s := r.sess(name)
	slot, _ := slotOf(s, r.item)
	if slot < 0 {
		return
	}
	fishAction(r.t, s, "drop_item", map[string]any{"item_id": r.item, "from_slot": float64(slot), "from_slot_type": "general", "quantity": float64(qty)})
}

// take picks up qty (all: 0) of the first pile of the item; nothing if none.
func (r *orderRig) take(name string, qty int) *GameActionResponse {
	s := r.sess(name)
	for _, d := range groundHere(s) {
		if d.Item == r.item {
			params := map[string]any{"pile": d.ID}
			if qty > 0 {
				params["quantity"] = float64(qty)
			}
			resp, err := processGameAction(s, GameAction{Type: "pickup_item", Params: params})
			if err != nil { // a full pack: nothing taken
				return &GameActionResponse{Success: false, Message: err.Error()}
			}
			return resp
		}
	}
	return nil
}

// keep is a kept save to disk; it returns the HTTP status.
func (r *orderRig) keep(name string) int {
	body, _ := json.Marshal(map[string]string{"npub": orderPlayers[name], "save_id": orderSaveID})
	rec := httptest.NewRecorder()
	SaveSessionHandler(rec, httptest.NewRequest(http.MethodPost, "/api/session/save", bytes.NewReader(body)))
	return rec.Code
}

// step runs one named step.
func (r *orderRig) step(s string) {
	r.t.Helper()
	switch s {
	case "dropA":
		r.drop("A", r.total)
	case "dropA-part":
		r.drop("A", r.total/2)
	case "keepA":
		r.keep("A")
	case "keepB":
		r.keep("B")
	case "tick":
		session.JournalAllSessions()
	case "takeA":
		r.take("A", 0)
	case "takeB":
		r.take("B", 0)
	case "takeB-part":
		r.take("B", 4)
	case "packB-nearly-full":
		// Room for 3 more of a stack of 25, nowhere else: the rest stays down.
		slots := orderSlots(&r.sess("B").SaveData)
		slots[0] = map[string]interface{}{"item": r.item, "quantity": 22}
		for i := 1; i < len(slots); i++ {
			slots[i] = map[string]interface{}{"item": "bedroll", "quantity": 1}
		}
		r.total += 22
	case "packB-full":
		slots := orderSlots(&r.sess("B").SaveData)
		for i := range slots {
			slots[i] = map[string]interface{}{"item": "bedroll", "quantity": 1}
		}
	case "crash":
		r.restart()
	case "reloadB":
		if _, err := session.GetSessionManager().ReloadSession(orderPlayers["B"], orderSaveID); err != nil {
			r.t.Fatalf("reload: %v", err)
		}
	default:
		r.t.Fatalf("unknown step %q", s)
	}
}

// checkEveryStop loads each recorded disk state from scratch and counts the
// item: never more than there are.
func (r *orderRig) checkEveryStop(label string) {
	r.t.Helper()
	durable.Hook = nil
	states := append(r.states, r.capture())
	for i, st := range states {
		dir := r.t.TempDir()
		for rel, f := range st {
			p := filepath.Join(dir, rel)
			os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, f.data, 0o644); err != nil {
				r.t.Fatal(err)
			}
			os.Chtimes(p, f.mod, f.mod)
		}
		pointAt(dir)
		r.restart()
		if n := r.count(); n > r.total {
			r.t.Errorf("%s: stopped at write %d of %d, %d %s came back (there are %d)", label, i, len(states)-1, n, r.item, r.total)
		}
	}
	pointAt(r.root)
}

// The orders of play: each one also runs with a stop (and a fresh start from
// disk) between any two steps.
func TestGroundAndSavesStayInStep(t *testing.T) {
	orders := []struct {
		name  string
		item  string
		qty   int
		steps []string
	}{
		{"drop-keep-tick-take-keep", "rope", 1, []string{"dropA", "keepA", "tick", "takeB", "keepB", "tick"}},
		{"drop-tick-keep-take-tick-keep", "rope", 1, []string{"dropA", "tick", "keepA", "takeB", "tick", "keepB"}},
		{"take-before-the-tick", "rope", 1, []string{"dropA", "keepA", "takeB", "keepB", "keepA", "tick"}},
		{"own-drop-back", "rope", 1, []string{"dropA", "tick", "takeA", "keepA", "tick"}},
		{"take-then-reload", "rope", 1, []string{"dropA", "keepA", "takeB", "reloadB", "keepB", "tick"}},
		{"part-of-a-stack", "arrows", 10, []string{"dropA", "keepA", "takeB-part", "keepB", "tick", "takeB", "keepB"}},
		{"half-dropped", "arrows", 10, []string{"dropA-part", "keepA", "tick", "takeB", "keepB", "dropA", "keepA"}},
		{"pack-nearly-full", "arrows", 10, []string{"packB-nearly-full", "dropA", "keepA", "takeB", "keepB", "tick"}},
		{"pack-full", "arrows", 10, []string{"packB-full", "dropA", "keepA", "takeB", "keepB", "tick"}},
	}
	for _, o := range orders {
		for stopAt := -1; stopAt <= len(o.steps); stopAt++ {
			steps := append([]string{}, o.steps...)
			label := o.name
			if stopAt >= 0 {
				steps = append(steps[:stopAt], append([]string{"crash"}, steps[stopAt:]...)...)
				label = fmt.Sprintf("%s/stop-%d", o.name, stopAt)
			}
			t.Run(label, func(t *testing.T) {
				r := newOrderRig(t, o.item, o.qty)
				for _, s := range steps {
					r.step(s)
					if n := r.count(); n > r.total {
						t.Fatalf("after %s: %d %s (there are %d)", s, n, o.item, r.total)
					}
				}
				// Without a stop or a reload nothing goes missing either.
				if stopAt < 0 && !strings.Contains(o.name, "reload") {
					if n := r.count(); n != r.total {
						t.Fatalf("%d %s at the end, want %d", n, o.item, r.total)
					}
				}
				r.checkEveryStop(label)
			})
		}
	}
}

// A ground write that fails takes nothing off the ground and puts nothing in
// the pack, and no save goes through while the ground can't be kept.
func TestAGroundWriteThatFailsUndoesThePickup(t *testing.T) {
	r := newOrderRig(t, "rope", 1)
	r.step("dropA")
	r.step("keepA")
	ground := world.GroundFile
	r.fail = func(p string) bool { return p == ground }

	if resp := r.take("B", 0); resp == nil || resp.Success {
		t.Fatalf("pickup with the ground unwritable: %+v", resp)
	}
	if n := gameutil.CountItem(&r.sess("B").SaveData, "rope"); n != 0 {
		t.Fatalf("B holds %d rope after the pickup was undone", n)
	}
	if len(groundHere(r.sess("B"))) != 1 {
		t.Fatal("the pile isn't back where it lay")
	}
	if code := r.keep("B"); code == http.StatusOK {
		t.Fatal("a save went through while the ground couldn't be kept")
	}
	r.fail = nil
	if code := r.keep("B"); code != http.StatusOK {
		t.Fatalf("save once the ground is writable: %d", code)
	}
	if r.count() != 1 {
		t.Fatalf("%d rope in play", r.count())
	}
	r.checkEveryStop("failed pickup")
}

// A kept save whose drops can't be written to the ground file still keeps
// the save (without them); the drops reach the file at the next write.
func TestDropsWaitForTheGroundFile(t *testing.T) {
	r := newOrderRig(t, "rope", 1)
	ground := world.GroundFile
	r.fail = func(p string) bool { return p == ground }
	r.step("dropA")
	if code := r.keep("A"); code != http.StatusOK {
		t.Fatalf("save: %d", code)
	}
	r.fail = nil
	r.step("tick")
	if _, err := os.Stat(ground); err != nil {
		t.Fatalf("the ground wasn't written at the next tick: %v", err)
	}
	r.step("takeB")
	r.step("keepB")
	if r.count() != 1 {
		t.Fatalf("%d rope in play", r.count())
	}
	r.checkEveryStop("late ground write")
}

// Preparing a signed save waits for the ground file the same way.
func TestASignedSaveWaitsForTheGround(t *testing.T) {
	r := newOrderRig(t, "rope", 1)
	r.step("dropA")
	r.step("keepA")
	ground := world.GroundFile
	r.fail = func(p string) bool { return p == ground }
	r.take("B", 0) // undone: the ground is now waiting to be written
	if _, err := prepareRelaySave(r.sess("B"), orderSaveID); err == nil {
		t.Fatal("a signed save was prepared while the ground couldn't be kept")
	}
	r.fail = nil
	if _, err := prepareRelaySave(r.sess("B"), orderSaveID); err != nil {
		t.Fatalf("prepare once the ground is writable: %v", err)
	}
	r.sess("B").PendingSave = nil
}

// Nothing is written when nothing changed.
func TestTheGroundIsWrittenOnlyWhenItChanges(t *testing.T) {
	r := newOrderRig(t, "rope", 1)
	writes := 0
	ground := world.GroundFile
	r.fail = func(p string) bool {
		if p == ground {
			writes++
		}
		return false
	}
	r.step("tick")
	r.step("keepB")
	if writes != 0 {
		t.Fatalf("%d ground writes with nothing on the ground", writes)
	}
	r.step("dropA")
	r.step("keepA") // one write: the pile goes down
	r.step("tick")
	r.step("tick")
	if writes != 1 {
		t.Fatalf("%d ground writes for one change", writes)
	}
}
