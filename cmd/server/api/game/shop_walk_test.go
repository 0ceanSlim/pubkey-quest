package game

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/0ceanslim/grain/client/core/tools"

	serverdb "pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/condition"
	"pubkey-quest/cmd/server/game/gameutil"
	"pubkey-quest/cmd/server/game/npc"
	"pubkey-quest/cmd/server/game/teleport"
	"pubkey-quest/cmd/server/session"
	"pubkey-quest/cmd/server/world"
	"pubkey-quest/types"
)

// Selling, walked the way a player does it: find the merchant on duty, talk,
// take the option that opens the shop, put an item on the counter, sell. Every
// merchant in the game, with a sample of everything they say they buy.

const shopSaveID = "save_424242"

// shopNpub is a made-up player key in its one valid spelling.
var shopNpub = func() string {
	npub, _ := tools.EncodePubkey(strings.Repeat("5a", 32))
	return npub
}()

type merchant struct {
	id, city string
	data     types.NPCData
	shop     types.ShopConfig
}

func allMerchants(t *testing.T) []merchant {
	t.Helper()
	rows, err := serverdb.GetDB().Query("SELECT id, COALESCE(location, ''), properties FROM npcs")
	if err != nil {
		t.Fatalf("npcs: %v", err)
	}
	defer rows.Close()
	var out []merchant
	for rows.Next() {
		var m merchant
		var props string
		if err := rows.Scan(&m.id, &m.city, &props); err != nil {
			t.Fatal(err)
		}
		if json.Unmarshal([]byte(props), &m.data) != nil || m.data.ShopConfig == nil {
			continue
		}
		raw, _ := json.Marshal(m.data.ShopConfig)
		json.Unmarshal(raw, &m.shop)
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	if len(out) < 30 {
		t.Fatalf("only %d merchants in the database", len(out))
	}
	return out
}

// shopSession is a character registered with the session manager, as the
// sell endpoint finds it: a rogue (Viper trades only with rogues and the
// wicked) with a full purse of Charisma 10 and an empty pack.
func shopSession(t *testing.T) *session.GameSession {
	t.Helper()
	bobSession(t) // database + test environment
	if !session.ValidNpub(shopNpub) {
		t.Fatal("test npub isn't a valid npub")
	}
	mgr := session.GetSessionManager()
	mgr.UnloadSession(shopNpub, shopSaveID)
	world.GetMerchantManager().CleanupPlayerStates(shopNpub)
	save := types.SaveFile{
		Race: "Human", Class: "Rogue", HP: 30, MaxHP: 30, Alignment: "True Neutral",
		Stats: map[string]interface{}{
			"strength": 14, "dexterity": 14, "constitution": 12,
			"intelligence": 10, "wisdom": 10, "charisma": 10,
		},
		Location: "goldenhaven", District: "center", TimeOfDay: 720, CurrentDay: 1,
	}
	sess, err := mgr.SessionManager.LoadSession(shopNpub, shopSaveID, func(string, string) (*types.SaveFile, error) { return &save, nil }, nil, nil, nil)
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	t.Cleanup(func() {
		mgr.UnloadSession(shopNpub, shopSaveID)
		world.GetMerchantManager().CleanupPlayerStates(shopNpub)
	})
	emptyPack(sess)
	return sess
}

func emptyPack(sess *session.GameSession) {
	slots := make([]interface{}, 4)
	for i := range slots {
		slots[i] = map[string]interface{}{"item": nil, "quantity": 0, "slot": i}
	}
	sess.SaveData.Inventory = map[string]interface{}{"general_slots": slots, "gear_slots": map[string]interface{}{}}
	sess.SellStaged, sess.SellStagedState = nil, nil
}

// onDutyHours lists, for each shift a merchant keeps their shop open (a
// place and what they'll talk about), the first hour of the week it runs.
func onDutyHours(m merchant) [][2]int {
	var out [][2]int
	seen := map[string]bool{}
	for day := 0; day < 7; day++ {
		for tod := 0; tod < 1440; tod += 60 {
			info := npc.ResolveNPCSchedule(&m.data, day, tod)
			if info == nil || info.CurrentSlot == nil || !slices.Contains(info.AvailableActions, "open_shop") {
				continue
			}
			if shift := fmt.Sprint(info.Location, info.AvailableDialogue); !seen[shift] {
				seen[shift] = true
				out = append(out, [2]int{day, tod})
			}
		}
	}
	return out
}

// standAt puts the player where the merchant is at that hour. A merchant
// with no shop hours is met on a POI walk (the wagon, the den, the hut).
func standAt(sess *session.GameSession, m merchant, at *[2]int) {
	s := &sess.SaveData
	sess.POINPCs = nil
	if at == nil {
		s.Location, s.District, s.Building = "kingdom-road", "", ""
		sess.POINPCs = map[string]bool{m.id: true}
		sess.POINPCPlace, sess.POINPCProgress = world.GroundKey(s), s.TravelProgress
		return
	}
	s.CurrentDay, s.TimeOfDay = at[0], at[1]
	place := npc.ResolveNPCSchedule(&m.data, at[0], at[1]).Location
	s.Location = m.city
	if npc.DetermineLocationType(place) == "building" {
		s.District, s.Building = "", place
	} else {
		s.District, s.Building = strings.TrimPrefix(place, m.city+"-"), ""
	}
}

// optionTarget is the dialogue node an offered option leads to (a plain node
// key, or a labelled option's "next").
func optionTarget(m merchant, key string) string {
	n, i, ok := parseOptKey(key)
	if !ok {
		return key
	}
	opts, _ := m.data.Dialogue[n].(map[string]interface{})["options"].([]interface{})
	if i < 0 || i >= len(opts) {
		return ""
	}
	o, _ := opts[i].(map[string]interface{})
	next, _ := o["next"].(string)
	return next
}

// leadsToShop reports whether a dialogue node opens the shop, or reaches one
// that does within depth more choices.
func leadsToShop(m merchant, node string, depth int) bool {
	nd, ok := m.data.Dialogue[node].(map[string]interface{})
	if !ok {
		return false
	}
	if a, _ := nd["action"].(string); a == "open_shop" || a == "open_sell" {
		return true
	}
	if depth == 0 {
		return false
	}
	opts, _ := nd["options"].([]interface{})
	for _, o := range opts {
		next, _ := o.(string)
		if om, ok := o.(map[string]interface{}); ok {
			next, _ = om["next"].(string)
		}
		if next != "" && next != node && leadsToShop(m, next, depth-1) {
			return true
		}
	}
	return false
}

// shopOption finds, among the options a conversation offers, one on the way
// into the shop.
func shopOption(m merchant, offered []string) string {
	for _, key := range offered {
		if leadsToShop(m, optionTarget(m, key), 2) {
			return key
		}
	}
	return ""
}

// openShopByTalking takes offered options toward the shop until it opens.
func openShopByTalking(sess *session.GameSession, m merchant, opts []string) error {
	for step := 0; step < 4; step++ {
		key := shopOption(m, opts)
		if key == "" {
			return fmt.Errorf("no option on the way to the shop (offered %v)", opts)
		}
		r, err := processGameAction(sess, GameAction{Type: "npc_dialogue_choice", Params: map[string]any{"npc_id": m.id, "choice": key}})
		if err != nil || r == nil || !r.Success {
			return fmt.Errorf("choosing %q: %+v %v", key, r, err)
		}
		if r.Delta["open_shop"] == m.id {
			return nil
		}
		dlg, _ := r.Delta["npc_dialogue"].(map[string]interface{})
		opts, _ = dlg["options"].([]string)
	}
	return fmt.Errorf("talked in circles")
}

func talk(t *testing.T, sess *session.GameSession, m merchant) ([]string, string) {
	t.Helper()
	r, err := processGameAction(sess, GameAction{Type: "talk_to_npc", Params: map[string]any{"npc_id": m.id}})
	if err != nil || r == nil || !r.Success {
		msg := ""
		if r != nil {
			msg = r.Message
		}
		return nil, fmt.Sprintf("%v %s", err, msg)
	}
	dlg, _ := r.Delta["npc_dialogue"].(map[string]interface{})
	opts, _ := dlg["options"].([]string)
	return opts, ""
}

// Every merchant is open for business at some hour (or met on a walk), and on
// every shift they're open, talking to them offers a way into the shop, which
// opens it.
func TestEveryShopOpensFromItsDialogue(t *testing.T) {
	sess := shopSession(t)
	for _, m := range allMerchants(t) {
		hours := onDutyHours(m)
		var at []*[2]int
		for i := range hours {
			at = append(at, &hours[i])
		}
		if len(at) == 0 {
			if len(m.data.Schedule) > 0 {
				t.Errorf("%s: has a shop but is never on duty to open it", m.id)
				continue
			}
			at = []*[2]int{nil}
		}
		opened := false
		for _, h := range at {
			standAt(sess, m, h)
			if h != nil && !canTrade(sess, m.id) {
				t.Errorf("%s: on shop duty at day %d %02d:00 but can't trade", m.id, h[0], h[1]/60)
				break
			}
			opts, why := talk(t, sess, m)
			key := shopOption(m, opts)
			if key == "" {
				t.Errorf("%s at %v: no option opens the shop (offered %v; %s)", m.id, h, opts, why)
				break
			}
			if opened {
				continue
			}
			if err := openShopByTalking(sess, m, opts); err != nil {
				t.Errorf("%s: the shop didn't open: %v", m.id, err)
				break
			}
			opened = true
		}
	}
}

// sample is one thing to sell, as it sits in the pack.
type sample struct {
	id    string
	state map[string]interface{}
	why   string
}

func (s sample) String() string { return s.id + " (" + s.why + ")" }

type dbItem struct {
	id, kind string
	tags     []string
	value    int
}

func allItems(t *testing.T) []dbItem {
	t.Helper()
	rows, err := serverdb.GetDB().Query("SELECT id, item_type, COALESCE(tags, '[]'), COALESCE(json_extract(properties, '$.value'), 0) FROM items ORDER BY id")
	if err != nil {
		t.Fatalf("items: %v", err)
	}
	defer rows.Close()
	var out []dbItem
	for rows.Next() {
		var it dbItem
		var tags string
		var value float64
		if err := rows.Scan(&it.id, &it.kind, &tags, &value); err != nil {
			t.Fatal(err)
		}
		json.Unmarshal([]byte(tags), &it.tags)
		it.value = int(value)
		out = append(out, it)
	}
	return out
}

// sellable leaves out what no shop takes on purpose: quest items and gold.
func sellable(it dbItem) bool {
	return it.id != "gold-piece" && !isQuestItem(it.id)
}

// samplesFor is what a merchant says they buy: everything they stock, items
// carrying each tag they buy, and, at a general store, one of every kind of
// item plus the generated and conditioned ones.
func samplesFor(m merchant, items []dbItem, now int) []sample {
	var out []sample
	seen := map[string]bool{}
	add := func(id, why string, st map[string]interface{}) {
		key := fmt.Sprintf("%s|%v", id, st)
		if seen[key] {
			return
		}
		seen[key] = true
		if st == nil {
			st = condition.NewState(id, now)
		}
		out = append(out, sample{id: id, state: st, why: why})
	}
	for _, inv := range m.shop.Inventory {
		if !isQuestItem(inv.ItemID) && teleport.StoneCity(inv.ItemID) == "" {
			add(inv.ItemID, "stocked", nil)
		}
	}
	for _, tag := range m.shop.BuysTags {
		n := 0
		var top *dbItem
		for i, it := range items {
			if sellable(it) && slices.Contains(it.tags, tag) {
				if n < 3 {
					add(it.id, "buys "+tag, nil)
				}
				n++
				if top == nil || it.value > top.value {
					top = &items[i]
				}
			}
		}
		if n == 0 {
			out = append(out, sample{id: "", why: "no item carries buys_tag " + tag})
		} else {
			add(top.id, "dearest "+tag, nil) // past the trader's purse, maybe
		}
	}
	if m.shop.ShopType == "specialty" {
		return out
	}
	kinds := map[string]bool{}
	for _, it := range items {
		if sellable(it) && !kinds[it.kind] {
			kinds[it.kind] = true
			add(it.id, "kind "+it.kind, nil)
		}
	}
	for _, it := range items {
		switch {
		case !sellable(it):
		case strings.HasPrefix(it.id, "gem-") && strings.HasSuffix(it.id, "-uncut") && !seen["gem-uncut"]:
			seen["gem-uncut"] = true
			add(it.id, "rough gem", nil)
		case strings.HasPrefix(it.id, "fish-") && !seen["fish"]:
			seen["fish"] = true
			add(it.id, "fresh fish", nil)
			add(it.id, "spoiled fish", map[string]interface{}{condition.KeyMade: now - 1_000_000})
		case strings.HasSuffix(it.id, "-enchanted") && !seen["enchanted"]:
			seen["enchanted"] = true
			add(it.id, "enchanted jewelry", nil)
		case strings.HasPrefix(it.id, "ring-") && !strings.HasSuffix(it.id, "-enchanted") && !seen["ring"]:
			seen["ring"] = true
			add(it.id, "gem ring", nil)
		case slices.Contains(it.tags, "magic") && !seen["magic"]:
			seen["magic"] = true
			add(it.id, "magic item", nil)
		case condition.MaxDurability(it.id) > 0 && !seen["worn"]:
			seen["worn"] = true
			add(it.id, "badly worn", map[string]interface{}{condition.KeyWear: condition.MaxDurability(it.id) * 9 / 10})
		}
	}
	return out
}

func sellHTTP(handler http.Handler, merchantID, itemID string, qty int) (int, map[string]any) {
	body, _ := json.Marshal(map[string]any{"npub": shopNpub, "save_id": shopSaveID, "merchant_id": merchantID, "item_id": itemID, "quantity": qty, "action": "sell"})
	req := httptest.NewRequest(http.MethodPost, "/api/shop/sell", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// openBooks loads the shop as the browser does, so the trader's purse exists.
func openBooks(handler http.Handler, merchantID string) {
	req := httptest.NewRequest(http.MethodGet, "/api/shop/"+merchantID+"?npub="+shopNpub+"&save_id="+shopSaveID, nil)
	handler.ServeHTTP(httptest.NewRecorder(), req)
}

func merchantGold(id string) int {
	if st := world.GetMerchantManager().GetAllMerchantStatesForPlayer(shopNpub)[id]; st != nil {
		return st.CurrentGold
	}
	return -1
}

// Every merchant who buys pays for one of each thing they say they buy, the
// price they quoted on the counter: the player's gold goes up by exactly that,
// the trader's down by it, and the item leaves the pack for good. What's past
// the trader's purse is refused and comes back. A trader who doesn't buy
// refuses at the counter, and the item stays in the pack.
func TestEveryMerchantBuysWhatTheyShouldAtTheirPrice(t *testing.T) {
	sess := shopSession(t)
	items := allItems(t)
	handler := session.SerializeRequests(http.HandlerFunc(ShopHandler))
	for _, m := range allMerchants(t) {
		hours := onDutyHours(m)
		var at *[2]int
		if len(hours) > 0 {
			at = &hours[0]
		}
		if !m.shop.BuysItems {
			standAt(sess, m, at)
			emptyPack(sess)
			sess.SaveData.Inventory["general_slots"].([]interface{})[0] = map[string]interface{}{"item": "dagger", "quantity": 1}
			if r := act(t, sess, "stage_sell", map[string]any{"item_id": "dagger", "merchant_id": m.id, "from_slot": 0.0, "from_slot_type": "general"}); r.Success {
				t.Errorf("%s doesn't buy, yet took a dagger on the counter", m.id)
			}
			if gameutil.CountItem(&sess.SaveData, "dagger") != 1 {
				t.Errorf("%s: a refused dagger left the pack", m.id)
			}
			continue
		}
		for _, smp := range samplesFor(m, items, condition.Now(&sess.SaveData)) {
			if smp.id == "" {
				t.Errorf("%s: %s", m.id, smp.why)
				continue
			}
			world.GetMerchantManager().CleanupPlayerStates(shopNpub) // a full purse for each
			standAt(sess, m, at)
			emptyPack(sess)
			slot := map[string]interface{}{"item": smp.id, "quantity": 1}
			condition.ApplyState(slot, smp.state)
			sess.SaveData.Inventory["general_slots"].([]interface{})[0] = slot

			r := act(t, sess, "stage_sell", map[string]any{"item_id": smp.id, "merchant_id": m.id, "from_slot": 0.0, "from_slot_type": "general", "quantity": 1.0})
			if !r.Success {
				t.Errorf("%s won't take %s: %s", m.id, smp, r.Message)
				continue
			}
			quote, _ := r.Data["price"].(int)
			if gameutil.CountItem(&sess.SaveData, smp.id) != 0 || sess.SellStaged[smp.id] != 1 {
				t.Errorf("%s %s: the counter holds %d, the pack %d", m.id, smp, sess.SellStaged[smp.id], gameutil.CountItem(&sess.SaveData, smp.id))
				continue
			}
			openBooks(handler, m.id)
			purse, gold := merchantGold(m.id), gameutil.GetGoldQuantity(&sess.SaveData)
			code, out := sellHTTP(handler, m.id, smp.id, 1)
			if quote > purse && purse >= 0 {
				if code == http.StatusOK || sess.SellStaged[smp.id] != 1 {
					t.Errorf("%s bought %s for %d with %d in the till", m.id, smp, quote, purse)
				}
				if u := act(t, sess, "unstage_sell", map[string]any{"item_id": smp.id}); !u.Success || gameutil.CountItem(&sess.SaveData, smp.id) != 1 {
					t.Errorf("%s %s: refused sale didn't come back: %s", m.id, smp, u.Message)
				}
				continue
			}
			if code != http.StatusOK || out["success"] != true {
				t.Errorf("%s refused %s at the till: %d %v", m.id, smp, code, out)
				continue
			}
			if got := gameutil.GetGoldQuantity(&sess.SaveData) - gold; got != quote {
				t.Errorf("%s %s: quoted %d, paid %d", m.id, smp, quote, got)
			}
			if got := purse - merchantGold(m.id); got != quote {
				t.Errorf("%s %s: quoted %d, the till paid out %d", m.id, smp, quote, got)
			}
			if gameutil.CountItem(&sess.SaveData, smp.id) != 0 || len(sess.SellStaged) != 0 {
				t.Errorf("%s %s: sold, but the pack has %d and the counter %v", m.id, smp, gameutil.CountItem(&sess.SaveData, smp.id), sess.SellStaged)
			}
			if code, _ := sellHTTP(handler, m.id, smp.id, 1); code == http.StatusOK {
				t.Errorf("%s %s: sold the same item twice", m.id, smp)
			}
		}
	}
}

// A specialty shop turns away what it doesn't deal in, and the item stays.
func TestASpecialtyShopRefusesOtherTrades(t *testing.T) {
	sess := shopSession(t)
	m := merchantByID(t, "fishmonger")
	standAt(sess, m, &onDutyHours(m)[0])
	sess.SaveData.Inventory["general_slots"].([]interface{})[0] = map[string]interface{}{"item": "longsword", "quantity": 1}
	if r := act(t, sess, "stage_sell", map[string]any{"item_id": "longsword", "merchant_id": m.id, "from_slot": 0.0, "from_slot_type": "general"}); r.Success {
		t.Fatal("the fishmonger took a longsword")
	}
	if gameutil.CountItem(&sess.SaveData, "longsword") != 1 {
		t.Fatal("the refused longsword left the pack")
	}
}

func merchantByID(t *testing.T, id string) merchant {
	t.Helper()
	for _, m := range allMerchants(t) {
		if m.id == id {
			return m
		}
	}
	t.Fatalf("no merchant %s", id)
	return merchant{}
}

// Two sells of one counter item at the same moment pay once: requests for a
// character run one at a time, and the second finds the counter empty.
func TestTwoSellsAtOnceOnlyPayOnce(t *testing.T) {
	sess := shopSession(t)
	m := merchantByID(t, "trade-merchant")
	standAt(sess, m, &onDutyHours(m)[0])
	sess.SaveData.Inventory["general_slots"].([]interface{})[0] = map[string]interface{}{"item": "longsword", "quantity": 1}
	r := act(t, sess, "stage_sell", map[string]any{"item_id": "longsword", "merchant_id": m.id, "from_slot": 0.0, "from_slot_type": "general"})
	if !r.Success {
		t.Fatalf("stage: %s", r.Message)
	}
	quote := r.Data["price"].(int)
	handler := session.SerializeRequests(http.HandlerFunc(ShopHandler))
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i], _ = sellHTTP(handler, m.id, "longsword", 1)
		}(i)
	}
	wg.Wait()
	paid := 0
	for _, c := range codes {
		if c == http.StatusOK {
			paid++
		}
	}
	if paid != 1 || gameutil.GetGoldQuantity(&sess.SaveData) != quote {
		t.Fatalf("%d of 8 sells went through; gold %d, quote %d", paid, gameutil.GetGoldQuantity(&sess.SaveData), quote)
	}
}

// fullPack fills every general slot.
func fullPack(sess *session.GameSession, first map[string]interface{}) {
	slots := sess.SaveData.Inventory["general_slots"].([]interface{})
	slots[0] = first
	fill := []string{"dagger", "torch", "rope", "bedroll"}
	for i := 1; i < len(slots); i++ {
		slots[i] = map[string]interface{}{"item": fill[i%len(fill)], "quantity": 1}
	}
}

// What goes on the counter comes back: onto its own stack in a full pack;
// when there's truly no room it stays on the counter, and a save (or a
// death) puts it on the ground at your feet rather than nowhere.
func TestTheCounterNeverLosesAnything(t *testing.T) {
	sess := shopSession(t)
	m := merchantByID(t, "trade-merchant")
	standAt(sess, m, &onDutyHours(m)[0])
	fullPack(sess, map[string]interface{}{"item": "arrows", "quantity": 5})

	stage := func(id string) *GameActionResponse {
		return act(t, sess, "stage_sell", map[string]any{"item_id": id, "merchant_id": m.id, "from_slot": 0.0, "from_slot_type": "general"})
	}
	if r := stage("arrows"); !r.Success {
		t.Fatalf("stage an arrow: %s", r.Message)
	}
	if r := act(t, sess, "unstage_sell", map[string]any{"item_id": "arrows"}); !r.Success || gameutil.CountItem(&sess.SaveData, "arrows") != 5 {
		t.Fatalf("an arrow didn't go back on its stack in a full pack: %s (have %d)", r.Message, gameutil.CountItem(&sess.SaveData, "arrows"))
	}

	// Stage the whole stack, then something else takes its slot.
	act(t, sess, "stage_sell", map[string]any{"item_id": "arrows", "merchant_id": m.id, "from_slot": 0.0, "from_slot_type": "general", "quantity": 5.0})
	sess.SaveData.Inventory["general_slots"].([]interface{})[0] = map[string]interface{}{"item": "lantern-hooded", "quantity": 1}
	if r := act(t, sess, "unstage_sell", map[string]any{"item_id": "arrows", "quantity": 5.0}); r.Success {
		t.Fatal("took back 5 arrows into a full pack")
	}
	if sess.SellStaged["arrows"] != 5 {
		t.Fatalf("a failed take-back lost arrows: counter %v", sess.SellStaged)
	}
	ReturnStagedSales(sess)
	ground := 0
	for _, d := range sess.Ground.List(groundSpot(sess), sess.Npub) {
		if d.Item == "arrows" {
			ground += d.Quantity
		}
	}
	if ground != 5 || len(sess.SellStaged) != 0 {
		t.Fatalf("a save with a full pack: %d arrows on the ground, counter %v", ground, sess.SellStaged)
	}
}

// A pouch with something in it can't go on the counter (or the ground, or be
// destroyed): its contents would stay behind in the empty slot, out of sight.
// Empty, it sells. And what's inside sells straight from the open pouch.
func TestPouchesAndTheCounter(t *testing.T) {
	sess := shopSession(t)
	m := merchantByID(t, "trade-merchant")
	standAt(sess, m, &onDutyHours(m)[0])
	pouch := map[string]interface{}{"item": "pouch", "quantity": 1, "contents": []interface{}{
		map[string]interface{}{"item": nil, "quantity": 0, "slot": 0},
		map[string]interface{}{"item": "arrows", "quantity": 3, "slot": 1},
	}}
	sess.SaveData.Inventory["general_slots"].([]interface{})[0] = pouch
	for _, kind := range []string{"stage_sell", "destroy_item", "drop_item"} {
		if r := act(t, sess, kind, map[string]any{"item_id": "pouch", "merchant_id": m.id, "from_slot": 0.0, "from_slot_type": "general"}); r.Success {
			t.Errorf("%s took a pouch with arrows in it", kind)
		}
	}
	if gameutil.CountItem(&sess.SaveData, "pouch") != 1 {
		t.Fatal("the full pouch left the pack")
	}

	r := act(t, sess, "stage_sell", map[string]any{"item_id": "arrows", "merchant_id": m.id, "from_slot": 1.0, "from_slot_type": "container", "container_slot": 0.0})
	if !r.Success || sess.SellStaged["arrows"] != 1 {
		t.Fatalf("sell from the pouch: %s", r.Message)
	}
	if n := pouch["contents"].([]interface{})[1].(map[string]interface{})["quantity"]; n != 2 {
		t.Fatalf("the pouch holds %v arrows after one went on the counter", n)
	}
	handler := session.SerializeRequests(http.HandlerFunc(ShopHandler))
	if code, out := sellHTTP(handler, m.id, "arrows", 1); code != http.StatusOK {
		t.Fatalf("sell the pouch's arrow: %v", out)
	}
	if got := gameutil.GetGoldQuantity(&sess.SaveData); got != r.Data["price"].(int) {
		t.Fatalf("paid %d for a quote of %v", got, r.Data["price"])
	}

	pouch["contents"] = []interface{}{map[string]interface{}{"item": nil, "quantity": 0, "slot": 0}}
	if r := act(t, sess, "stage_sell", map[string]any{"item_id": "pouch", "merchant_id": m.id, "from_slot": 0.0, "from_slot_type": "general"}); !r.Success {
		t.Fatalf("an empty pouch won't sell: %s", r.Message)
	}
}

// Gold and quest items never go on the counter; a page that went away
// mid-sale gets its counter back when a shop next opens fresh.
func TestTheCounterRefusesAndReturns(t *testing.T) {
	sess := shopSession(t)
	m := merchantByID(t, "trade-merchant")
	standAt(sess, m, &onDutyHours(m)[0])
	slots := sess.SaveData.Inventory["general_slots"].([]interface{})
	slots[0] = map[string]interface{}{"item": "gold-piece", "quantity": 50}
	if r := act(t, sess, "stage_sell", map[string]any{"item_id": "gold-piece", "merchant_id": m.id, "from_slot": 0.0, "from_slot_type": "general"}); r.Success {
		t.Error("gold went on the counter")
	}
	for _, it := range allItems(t) {
		if isQuestItem(it.id) {
			slots[1] = map[string]interface{}{"item": it.id, "quantity": 1}
			if r := act(t, sess, "stage_sell", map[string]any{"item_id": it.id, "merchant_id": m.id, "from_slot": 1.0, "from_slot_type": "general"}); r.Success {
				t.Errorf("quest item %s went on the counter", it.id)
			}
			break
		}
	}

	slots[1] = map[string]interface{}{"item": "longsword", "quantity": 1}
	if r := act(t, sess, "stage_sell", map[string]any{"item_id": "longsword", "merchant_id": m.id, "from_slot": 1.0, "from_slot_type": "general"}); !r.Success {
		t.Fatalf("stage: %s", r.Message)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/shop/"+m.id+"?npub="+shopNpub+"&save_id="+shopSaveID+"&fresh=1", nil)
	session.SerializeRequests(http.HandlerFunc(ShopHandler)).ServeHTTP(httptest.NewRecorder(), req)
	if gameutil.CountItem(&sess.SaveData, "longsword") != 1 || len(sess.SellStaged) != 0 {
		t.Fatalf("a fresh shop left the old counter: pack %d, counter %v", gameutil.CountItem(&sess.SaveData, "longsword"), sess.SellStaged)
	}
}
