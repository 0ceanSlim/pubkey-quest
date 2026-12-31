package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/0ceanslim/grain/client/core"
	"github.com/0ceanslim/grain/client/core/tools"
	nostr "github.com/0ceanslim/grain/server/types"

	"pubkey-quest/cmd/server/api/game"
	serverdb "pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/durable"
	"pubkey-quest/cmd/server/game/gameutil"
	"pubkey-quest/cmd/server/ledger"
	"pubkey-quest/cmd/server/session"
	"pubkey-quest/cmd/server/utils"
	"pubkey-quest/cmd/server/world"
	"pubkey-quest/tests/helpers"
	"pubkey-quest/types"
)

// The signed-save path end to end, with a key made for the test and a relay
// stand-in: the server prepares the event, the "browser" signs it, the server
// checks it, broadcasts it and keeps it (disk copy, event, ledger), and only
// then lays the character's drops on the shared ground.

const publishSaveID = "save_626262"

type publishRig struct {
	t       *testing.T
	signer  *core.EventSigner
	npub    string
	relayOK bool
	sent    []*nostr.Event
}

func newPublishRig(t *testing.T) *publishRig {
	t.Helper()
	helpers.SetupTestEnvironment(t)
	if err := serverdb.InitDatabase(); err != nil {
		t.Fatal(err)
	}
	signer, err := core.NewEventSignerFromRandom()
	if err != nil {
		t.Fatal(err)
	}
	npub, err := tools.EncodePubkey(signer.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	r := &publishRig{t: t, signer: signer, npub: npub, relayOK: true}

	dir := t.TempDir()
	oldSaves, oldJournals, oldLedger, oldGround, oldWorld := session.SavesDirectory, session.JournalDir, ledger.Dir, world.GroundFile, world.World
	oldConf, oldUser, oldPublish := utils.AppConfig.Saves, signedInUser, publishToRelays
	session.SavesDirectory = filepath.Join(dir, "saves")
	session.JournalDir = filepath.Join(dir, "sessions")
	ledger.Dir = filepath.Join(dir, "ledger")
	world.GroundFile = filepath.Join(dir, "ground.json")
	world.World = world.NewSharedGround()
	utils.AppConfig.Saves = utils.SavesConfig{Relay: true, Validation: true, MaxSlots: 5}
	signedInUser = func(*http.Request) string { return signer.PublicKey() }
	publishToRelays = func(_ context.Context, _ string, ev *nostr.Event) ([]core.BroadcastResult, bool) {
		r.sent = append(r.sent, ev)
		if !r.relayOK {
			return []core.BroadcastResult{{RelayURL: "wss://stand-in.example", Reason: "blocked"}}, true
		}
		return []core.BroadcastResult{{RelayURL: "wss://stand-in.example", Success: true, Accepted: true}}, true
	}
	mgr := session.GetSessionManager()
	t.Cleanup(func() {
		durable.Hook = nil
		mgr.UnloadSession(npub, publishSaveID)
		session.SavesDirectory, session.JournalDir, ledger.Dir, world.GroundFile, world.World = oldSaves, oldJournals, oldLedger, oldGround, oldWorld
		utils.AppConfig.Saves, signedInUser, publishToRelays = oldConf, oldUser, oldPublish
	})

	save := types.SaveFile{
		D: "Tester", Race: "Human", Class: "Fighter", HP: 30, MaxHP: 30, Alignment: "True Neutral",
		Stats: map[string]interface{}{
			"strength": 14, "dexterity": 12, "constitution": 14,
			"intelligence": 10, "wisdom": 10, "charisma": 10,
		},
		Location: "goldenhaven", District: "center", TimeOfDay: 720, CurrentDay: 1,
		Inventory: map[string]interface{}{
			"general_slots": []interface{}{
				map[string]interface{}{"item": "rope", "quantity": 1},
				map[string]interface{}{"item": "", "quantity": 0},
			},
			"gear_slots": map[string]interface{}{},
		},
	}
	if err := session.WriteSaveFile(session.GetSavePath(npub, publishSaveID), &save); err != nil {
		t.Fatal(err)
	}
	sess, err := mgr.LoadSession(npub, publishSaveID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	// The rope is dropped: out of the pack, onto the character's own ground.
	gameutil.ConsumeItem(&sess.SaveData, "rope", 1)
	sess.Ground.Add(world.Spot{Key: "goldenhaven|center||"}, "rope", 1)
	return r
}

func (r *publishRig) sess() *session.GameSession {
	s, err := session.GetSessionManager().GetSession(r.npub, publishSaveID)
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

func postJSON(h http.HandlerFunc, path string, body any) (int, map[string]any) {
	raw, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw)))
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// prepare presses Save and signs what the server hands back.
func (r *publishRig) prepare() *nostr.Event {
	r.t.Helper()
	code, out := postJSON(game.SaveSessionHandler, "/api/session/save", map[string]string{"npub": r.npub, "save_id": publishSaveID})
	if code != http.StatusOK || out["sign"] == nil {
		r.t.Fatalf("prepare: %d %v", code, out)
	}
	raw, _ := json.Marshal(out["sign"])
	var u game.UnsignedSave
	if err := json.Unmarshal(raw, &u); err != nil {
		r.t.Fatal(err)
	}
	ev := &nostr.Event{Kind: u.Kind, CreatedAt: u.CreatedAt, Tags: u.Tags, Content: u.Content}
	if err := r.signer.SignEvent(ev); err != nil {
		r.t.Fatal(err)
	}
	return ev
}

func (r *publishRig) publish(ev *nostr.Event) (int, map[string]any) {
	return postJSON(PublishSaveHandler, "/api/saves/publish", map[string]any{"npub": r.npub, "save_id": publishSaveID, "event": ev})
}

func ropeOnTheGround() int {
	n := 0
	for _, p := range world.World.Snapshot() {
		if p.Item == "rope" {
			n += p.Quantity
		}
	}
	return n
}

func TestASignedSaveIsKeptThenItsDropsGoPublic(t *testing.T) {
	r := newPublishRig(t)
	ev := r.prepare()
	if ropeOnTheGround() != 0 {
		t.Fatal("drops went public before the save was kept")
	}
	code, out := r.publish(ev)
	if code != http.StatusOK || out["success"] != true {
		t.Fatalf("publish: %d %v", code, out)
	}
	if len(r.sent) != 1 || r.sent[0].ID != ev.ID {
		t.Fatalf("broadcast %d events", len(r.sent))
	}
	entry, ok := ledger.Get(r.npub, game.SaveDTag(publishSaveID))
	if !ok || entry.EventID != ev.ID {
		t.Fatalf("ledger: %+v %v", entry, ok)
	}
	if cached := readCachedEvent(r.npub, publishSaveID); cached == nil || cached.ID != ev.ID {
		t.Fatal("the signed event isn't kept beside the save")
	}
	// The official server loads exactly that save (from the kept copy: no relay).
	loaded, err := relaySaveSource(r.npub, publishSaveID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if gameutil.CountItem(loaded, "rope") != 0 {
		t.Fatal("the kept save still holds the dropped rope")
	}
	// Now, and only now, the rope is anyone's, on disk too.
	if ropeOnTheGround() != 1 || len(r.sess().Ground.Snapshot()) != 0 {
		t.Fatalf("after the save: %d on the shared ground, %d still the character's own", ropeOnTheGround(), len(r.sess().Ground.Snapshot()))
	}
	data, err := os.ReadFile(world.GroundFile)
	if err != nil || !strings.Contains(string(data), `"rope"`) {
		t.Fatalf("the ground file doesn't show the rope: %v", err)
	}
	if r.sess().PendingSave != nil {
		t.Fatal("the save is still pending")
	}
}

func TestASignedSaveNoRelayKeptChangesNothing(t *testing.T) {
	r := newPublishRig(t)
	r.relayOK = false
	if code, _ := r.publish(r.prepare()); code != http.StatusBadGateway {
		t.Fatalf("no relay stored it, got %d", code)
	}
	if _, ok := ledger.Get(r.npub, game.SaveDTag(publishSaveID)); ok {
		t.Fatal("the ledger moved for a save no relay kept")
	}
	if readCachedEvent(r.npub, publishSaveID) != nil {
		t.Fatal("an unkept save was written beside the old one")
	}
	if ropeOnTheGround() != 0 || len(r.sess().Ground.Snapshot()) != 1 {
		t.Fatal("drops went public for a save no relay kept")
	}
}

func TestASignedSaveMustMatchWhatWasPrepared(t *testing.T) {
	r := newPublishRig(t)
	ev := r.prepare()
	forged := *ev
	forged.Content = strings.Replace(ev.Content, "a", "b", 1)
	r.signer.SignEvent(&forged) // properly signed, but not what the game prepared
	if code, _ := r.publish(&forged); code != http.StatusBadRequest {
		t.Fatalf("a changed save: %d", code)
	}
	bad := *ev
	bad.Sig = strings.Repeat("0", len(ev.Sig))
	if code, _ := r.publish(&bad); code != http.StatusBadRequest {
		t.Fatalf("a bad signature: %d", code)
	}
	other, _ := core.NewEventSignerFromRandom()
	stranger := *ev
	other.SignEvent(&stranger)
	if code, _ := r.publish(&stranger); code != http.StatusForbidden {
		t.Fatalf("someone else's key: %d", code)
	}
	if len(r.sent) != 0 || ropeOnTheGround() != 0 {
		t.Fatal("a refused save was broadcast or published drops")
	}
	if code, _ := r.publish(ev); code != http.StatusOK {
		t.Fatalf("the real one afterwards: %d", code)
	}
}

// If the ledger can't be written, the drops stay the character's own: this
// server would still load the save before it.
func TestASignedSaveWhoseLedgerFailsKeepsItsDrops(t *testing.T) {
	r := newPublishRig(t)
	ev := r.prepare()
	durable.Hook = func(path string) error {
		if strings.HasPrefix(path, ledger.Dir) {
			return errors.New("no space left on device")
		}
		return nil
	}
	r.publish(ev)
	if ropeOnTheGround() != 0 || len(r.sess().Ground.Snapshot()) != 1 {
		t.Fatalf("drops went public without a ledger entry: %d on the ground", ropeOnTheGround())
	}
}
