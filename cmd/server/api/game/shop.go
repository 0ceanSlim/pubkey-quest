package game

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"pubkey-quest/cmd/server/game/events"
	"pubkey-quest/cmd/server/game/numfmt"
	"slices"
	"strings"

	"pubkey-quest/cmd/server/api/character"
	"pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/condition"
	"pubkey-quest/cmd/server/game/effects"
	"pubkey-quest/cmd/server/game/gameutil"
	"pubkey-quest/cmd/server/game/inventory"
	"pubkey-quest/cmd/server/game/npc"
	"pubkey-quest/cmd/server/game/shop"
	"pubkey-quest/cmd/server/game/status"
	"pubkey-quest/cmd/server/game/teleport"
	"pubkey-quest/cmd/server/session"
	"pubkey-quest/cmd/server/world"
	"pubkey-quest/types"
)

// parseIntervalToMinutes delegates to game/shop package
func parseIntervalToMinutes(interval string) int {
	return shop.ParseIntervalToMinutes(interval)
}

// getCharismaFromSession returns the player's EFFECTIVE charisma — base charisma
// with active ability-modifier effects folded in (effects.EffectiveStats, the
// same value checks roll against). This is what shop pricing keys off, so a CHA
// buff/debuff shifts buy and sell prices just like it shifts skill checks.
// Never past types.ScoreCap.
func getCharismaFromSession(npub, saveID string) int {
	sess, err := session.GetSessionManager().GetSession(npub, saveID)
	if err != nil {
		log.Printf("⚠️ Failed to get session for charisma lookup: %v", err)
		return 10 // Default charisma
	}
	return effects.Ability(&sess.SaveData, "charisma")
}

// itemRestockMinutes is an item's own restock period: set when the stock entry
// names a restock_interval ("daily", "weekly", or minutes), else 0 and the item
// refills with the rest of the shop.
func itemRestockMinutes(invItem types.ShopInventoryItem) int {
	if invItem.RestockInterval == "" {
		return 0
	}
	return parseIntervalToMinutes(invItem.RestockInterval)
}

// calculateBuyPrice delegates to game/shop package
func calculateBuyPrice(basePrice int, shopConfig types.ShopConfig, charisma int) int {
	return shop.CalculateBuyPrice(basePrice, shopConfig, charisma)
}

// calculateSellPrice delegates to game/shop package
func calculateSellPrice(basePrice int, shopConfig types.ShopConfig, charisma int) int {
	return shop.CalculateSellPrice(basePrice, shopConfig, charisma)
}

// ShopDataResponse represents the shop data returned by GET /api/shop/{merchant_id}
// swagger:model ShopDataResponse
type ShopDataResponse struct {
	MerchantID           string                   `json:"merchant_id" example:"blacksmith-john"`
	MerchantName         string                   `json:"merchant_name" example:"John"`
	ShopType             string                   `json:"shop_type" example:"general"`
	BuysItems            bool                     `json:"buys_items" example:"true"`
	CurrentGold          int                      `json:"current_gold" example:"500"`
	MaxGold              int                      `json:"max_gold" example:"1000"`
	BuyPriceMultiplier   float64                  `json:"buy_price_multiplier" example:"1.2"`
	SellPriceMultiplier  float64                  `json:"sell_price_multiplier" example:"0.5"`
	Inventory            []map[string]interface{} `json:"inventory"`
	ItemRestockInterval  int                      `json:"item_restock_interval" example:"10"`
	GoldRestockInterval  int                      `json:"gold_restock_interval" example:"30"`
	TimeUntilItemRestock int                      `json:"time_until_item_restock" example:"5"`
	TimeUntilGoldRestock int                      `json:"time_until_gold_restock" example:"15"`
	JustRestocked        bool                     `json:"just_restocked" example:"false"`
}

// ShopTransactionResponse represents the response from buy/sell operations
// swagger:model ShopTransactionResponse
type ShopTransactionResponse struct {
	Success     bool   `json:"success" example:"true"`
	Message     string `json:"message" example:"Bought 1x Longsword for 15g"`
	GoldSpent   int    `json:"gold_spent,omitempty" example:"15"`
	GoldEarned  int    `json:"gold_earned,omitempty" example:"7"`
	NewGold     int    `json:"new_gold" example:"85"`
	ItemsBought int    `json:"items_bought,omitempty" example:"1"`
	ItemsSold   int    `json:"items_sold,omitempty" example:"1"`
	Error       string `json:"error,omitempty"`
}

// ShopHandler godoc
// @Summary      Shop operations
// @Description  GET /{merchant_id}: Get shop data with inventory and prices. POST /buy: Buy items. POST /sell: Sell items.
// @Tags         Shop
// @Accept       json
// @Produce      json
// @Param        merchant_id  path      string                  false  "Merchant ID (for GET)"
// @Param        npub         query     string                  false  "Nostr public key (for GET)"
// @Param        save_id      query     string                  false  "Save file ID (for GET)"
// @Param        transaction  body      types.ShopTransaction   false  "Transaction data (for POST)"
// @Success      200          {object}  ShopDataResponse        "Shop data (GET)"
// @Success      200          {object}  ShopTransactionResponse "Transaction result (POST)"
// @Failure      400          {object}  map[string]interface{}  "Invalid request"
// @Failure      404          {object}  map[string]interface{}  "Merchant or session not found"
// @Failure      405          {string}  string                  "Method not allowed"
// @Router       /shop/{merchant_id} [get]
// @Router       /shop/buy [post]
// @Router       /shop/sell [post]
func ShopHandler(w http.ResponseWriter, r *http.Request) {
	pathParts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/shop/"), "/")

	switch r.Method {
	case "GET":
		if len(pathParts) > 0 && pathParts[0] != "" {
			handleGetShop(w, r, pathParts[0])
		} else {
			http.Error(w, "Missing merchant ID", http.StatusBadRequest)
		}
	case "POST":
		if len(pathParts) > 0 {
			switch pathParts[0] {
			case "buy":
				handleBuyFromShop(w, r)
			case "sell":
				handleSellToShop(w, r)
			default:
				http.Error(w, "Invalid shop action", http.StatusBadRequest)
			}
		} else {
			http.Error(w, "Missing action", http.StatusBadRequest)
		}
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// Get shop data including inventory with prices
func handleGetShop(w http.ResponseWriter, r *http.Request, merchantID string) {
	// Get npub and saveID from query parameters
	npub := r.URL.Query().Get("npub")
	saveID := r.URL.Query().Get("save_id")
	if npub == "" {
		http.Error(w, "Missing npub parameter", http.StatusBadRequest)
		return
	}
	if saveID == "" {
		http.Error(w, "Missing save_id parameter", http.StatusBadRequest)
		return
	}

	log.Printf("📂 Loading shop data for merchant: %s (player: %s)", merchantID, npub[:12])

	// Get player charisma from in-memory session state
	playerCharisma := getCharismaFromSession(npub, saveID)

	// Get NPC data from database
	npcData, err := db.GetNPCByID(merchantID)
	if err != nil {
		log.Printf("❌ Error loading NPC: %v", err)
		http.Error(w, "Merchant not found", http.StatusNotFound)
		return
	}

	// Parse shop config - it's already in the ShopConfig field
	configJSON, err := json.Marshal(npcData.ShopConfig)
	if err != nil {
		log.Printf("❌ Error marshaling shop config: %v", err)
		http.Error(w, "Invalid shop configuration", http.StatusInternalServerError)
		return
	}

	var shopConfig types.ShopConfig
	if err := json.Unmarshal(configJSON, &shopConfig); err != nil {
		log.Printf("❌ Error parsing shop config: %v", err)
		http.Error(w, "Invalid shop configuration", http.StatusInternalServerError)
		return
	}

	// Initialize merchant inventory items for state manager
	initialInventory := make([]world.MerchantInventoryItem, 0)
	for _, invItem := range shopConfig.Inventory {
		initialInventory = append(initialInventory, world.MerchantInventoryItem{
			ItemID:         invItem.ItemID,
			CurrentStock:   invItem.Stock,
			MaxStock:       invItem.MaxStock,
			RestockRate:    invItem.RestockRate,
			RestockMinutes: itemRestockMinutes(invItem),
		})
	}

	// Parse intervals from JSON
	itemRestockInterval := 10 // Default: 10 minutes
	if shopConfig.ItemRestockInterval > 0 {
		itemRestockInterval = shopConfig.ItemRestockInterval
	}

	goldRestockInterval := 30 // Default: 30 minutes
	if shopConfig.GoldRestockInterval > 0 {
		goldRestockInterval = shopConfig.GoldRestockInterval
	}

	goldRegenInterval := 10 // Default: 10 minutes (1 game day)
	if shopConfig.GoldRegenInterval != "" {
		goldRegenInterval = parseIntervalToMinutes(shopConfig.GoldRegenInterval)
	}

	merchantManager := world.GetMerchantManager()
	merchantState, restocked := merchantManager.GetMerchantState(npub, merchantID, shopConfig.StartingGold, shopConfig.GoldRegenRate, initialInventory, itemRestockInterval, goldRestockInterval, goldRegenInterval)

	// Get item prices and current stock from merchant state
	itemsWithPrices := make([]map[string]any, 0)
	shopper, _ := session.GetSessionManager().GetSession(npub, saveID)
	// A shop opened with nothing on the browser's counter ("fresh"): anything
	// still on the server's counter was left there by a page that went away
	// mid-sale, so it goes back in the pack instead of waiting for a save.
	if shopper != nil && r.URL.Query().Get("fresh") == "1" && len(shopper.SellStaged) > 0 {
		ReturnStagedSales(shopper)
	}
	for _, invItem := range shopConfig.Inventory {
		// A Homeward Stone is only for those its keeper will attune one to,
		// and not while they already hold one: it stays on the shelf, greyed
		// out with the reason. You can only ever hold one, so it shows 1.
		unavailable := ""
		isStone := teleport.StoneCity(invItem.ItemID) != ""
		if isStone {
			if shopper == nil {
				continue
			}
			if ok, why := teleport.StoneForSale(&shopper.SaveData, teleport.StoneCity(invItem.ItemID)); !ok {
				unavailable = why
			}
		}
		item, err := db.GetItemByID(invItem.ItemID)
		if err != nil {
			log.Printf("⚠️ Item not found: %s", invItem.ItemID)
			continue
		}

		// Get current stock from merchant state
		currentStock := 0
		if stateItem, exists := merchantState.Inventory[invItem.ItemID]; exists {
			currentStock = stateItem.CurrentStock
		}

		// Calculate buy/sell prices with shop type and charisma modifiers
		basePrice := item.Value
		buyPrice := calculateBuyPrice(basePrice, shopConfig, playerCharisma)   // Player pays this (affected by shop type + charisma)
		sellPrice := calculateSellPrice(basePrice, shopConfig, playerCharisma) // Merchant pays player this (affected by charisma only)

		if isStone && currentStock > 1 {
			currentStock = 1
		}

		listed := map[string]any{
			"item_id":     invItem.ItemID,
			"name":        item.Name,
			"description": item.Description,
			"type":        item.Type,
			"value":       basePrice,
			"buy_price":   buyPrice,     // What player pays to buy
			"sell_price":  sellPrice,    // What player gets when selling
			"stock":       currentStock, // Current stock from merchant state
			"max_stock":   invItem.MaxStock,
		}
		if unavailable != "" {
			listed["unavailable"] = unavailable
		}
		itemsWithPrices = append(itemsWithPrices, listed)
	}

	// Calculate time until next restock
	timeUntilItemRestock := merchantManager.GetTimeUntilRestock(npub, merchantID)
	timeUntilGoldRestock := merchantManager.GetTimeUntilGoldRestock(npub, merchantID)

	response := map[string]any{
		"merchant_id":             merchantID,
		"merchant_name":           npcData.Name,
		"shop_type":               shopConfig.ShopType,
		"buys_items":              shopConfig.BuysItems,
		"current_gold":            merchantState.CurrentGold, // Current gold from state
		"max_gold":                shopConfig.MaxGold,
		"buy_price_multiplier":    shopConfig.BuyPriceMultiplier,
		"sell_price_multiplier":   shopConfig.SellPriceMultiplier,
		"inventory":               itemsWithPrices,
		"item_restock_interval":   itemRestockInterval,       // Minutes between item restocks
		"gold_restock_interval":   goldRestockInterval,       // Minutes between gold restocks
		"time_until_item_restock": int(timeUntilItemRestock), // Minutes until next item restock
		"time_until_gold_restock": int(timeUntilGoldRestock), // Minutes until next gold restock
		"just_restocked":          restocked,                 // Whether merchant just restocked items
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
	log.Printf("✅ Loaded shop data for merchant: %s", merchantID)
}

// Buy items from shop
func handleBuyFromShop(w http.ResponseWriter, r *http.Request) {
	var transaction types.ShopTransaction
	if err := json.NewDecoder(r.Body).Decode(&transaction); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "Invalid transaction data",
		})
		return
	}

	// A zero or negative quantity would turn a purchase into a payout.
	if transaction.Quantity <= 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"success": false, "error": "Invalid quantity"})
		return
	}

	log.Printf("🛒 Processing buy: %s buying %dx %s from %s", transaction.Npub, transaction.Quantity, transaction.ItemID, transaction.MerchantID)

	sessionMgr := session.GetSessionManager()

	// Get session from memory (not disk!)
	session, err := sessionMgr.GetSession(transaction.Npub, transaction.SaveID)
	if err != nil {
		log.Printf("❌ Session not found: %v", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "Session not found",
		})
		return
	}

	save := &session.SaveData

	// Get merchant data
	npcData, err := db.GetNPCByID(transaction.MerchantID)
	if err != nil {
		log.Printf("❌ Error loading merchant: %v", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "Merchant not found",
		})
		return
	}
	if !canTrade(session, transaction.MerchantID) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "They aren't here to trade.",
		})
		return
	}

	// Parse shop config
	configJSON, _ := json.Marshal(npcData.ShopConfig)
	var shopConfig types.ShopConfig
	json.Unmarshal(configJSON, &shopConfig)

	// Find item in shop inventory config
	var shopItem *types.ShopInventoryItem
	for i := range shopConfig.Inventory {
		if shopConfig.Inventory[i].ItemID == transaction.ItemID {
			shopItem = &shopConfig.Inventory[i]
			break
		}
	}

	if shopItem == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "Item not in shop inventory",
		})
		return
	}
	if city := teleport.StoneCity(shopItem.ItemID); city != "" {
		if ok, why := teleport.StoneForSale(save, city); !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"success": false, "error": why})
			return
		}
		if transaction.Quantity > 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"success": false, "error": "You can only carry one of each Homeward Stone."})
			return
		}
	}

	// Get merchant state to check current stock
	initialInventory := make([]world.MerchantInventoryItem, 0)
	for _, invItem := range shopConfig.Inventory {
		initialInventory = append(initialInventory, world.MerchantInventoryItem{
			ItemID:         invItem.ItemID,
			CurrentStock:   invItem.Stock,
			MaxStock:       invItem.MaxStock,
			RestockRate:    invItem.RestockRate,
			RestockMinutes: itemRestockMinutes(invItem),
		})
	}

	itemRestockInterval := 10
	if shopConfig.ItemRestockInterval > 0 {
		itemRestockInterval = shopConfig.ItemRestockInterval
	}

	goldRestockInterval := 30
	if shopConfig.GoldRestockInterval > 0 {
		goldRestockInterval = shopConfig.GoldRestockInterval
	}

	goldRegenInterval := 10
	if shopConfig.GoldRegenInterval != "" {
		goldRegenInterval = parseIntervalToMinutes(shopConfig.GoldRegenInterval)
	}

	merchantManager := world.GetMerchantManager()
	merchantState, _ := merchantManager.GetMerchantState(transaction.Npub, transaction.MerchantID, shopConfig.StartingGold, shopConfig.GoldRegenRate, initialInventory, itemRestockInterval, goldRestockInterval, goldRegenInterval)

	// Check current stock from merchant state
	currentStock := 0
	if stateItem, exists := merchantState.Inventory[transaction.ItemID]; exists {
		currentStock = stateItem.CurrentStock
	}

	if currentStock < transaction.Quantity {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   fmt.Sprintf("Not enough stock (available: %d)", currentStock),
		})
		return
	}

	// Get item data for price
	item, err := db.GetItemByID(transaction.ItemID)
	if err != nil {
		log.Printf("❌ Error loading item: %v", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "Item not found",
		})
		return
	}

	// Calculate total cost with shop type and charisma modifiers (from session state)
	playerCharisma := getCharismaFromSession(transaction.Npub, transaction.SaveID)
	buyPrice := calculateBuyPrice(item.Value, shopConfig, playerCharisma)
	totalCost := buyPrice * transaction.Quantity
	log.Printf("💰 Price calculation: base=%dg, shop_type=%s, CHA=%d, final_price=%dg",
		item.Value, shopConfig.ShopType, playerCharisma, buyPrice)

	// Check player gold (using existing helper function)
	playerGold := gameutil.GetGoldQuantity(save)

	if playerGold < totalCost {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   fmt.Sprintf("Not enough gold (need %s, have %s)", numfmt.Commas(totalCost), numfmt.Commas(playerGold)),
		})
		return
	}

	// Try to add items to inventory first to see how many fit
	itemsAdded, err := addItemToInventory(save, transaction.ItemID, transaction.Quantity)
	if err != nil && itemsAdded == 0 {
		// No items could be added
		log.Printf("❌ Error adding item to inventory: %v", err)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   err.Error(),
			"message": "No room in inventory",
		})
		return
	}

	// Calculate actual cost for items that fit
	actualCost := buyPrice * itemsAdded

	// Deduct gold for items that were added; if it can't be taken, the
	// goods go back.
	if !gameutil.DeductGold(save, actualCost) {
		gameutil.ConsumeItem(save, transaction.ItemID, itemsAdded)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "Failed to deduct gold",
		})
		return
	}

	// Update encumbrance effects after buying items
	status.UpdateEncumbrancePenaltyEffects(save)
	noteAcquired(save, transaction.ItemID)
	questsBefore := markQuests(save)
	events.Record(save, events.Did, "shop-buy", 1)

	// Update session in memory (not disk!)
	if err := sessionMgr.UpdateSession(transaction.Npub, transaction.SaveID, session.SaveData); err != nil {
		log.Printf("❌ Failed to update session: %v", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "Failed to update session",
		})
		return
	}

	// Update merchant state (deduct stock, add gold from player)
	merchantManager.UpdateMerchantInventory(transaction.Npub, transaction.MerchantID, transaction.ItemID, -itemsAdded, actualCost)

	// Build response message
	var message string
	if itemsAdded < transaction.Quantity {
		message = fmt.Sprintf("Bought %dx %s for %s gold (inventory full - %d didn't fit)", itemsAdded, item.Name, numfmt.Commas(actualCost), transaction.Quantity-itemsAdded)
		log.Printf("⚠️ Partial buy: %s bought %dx %s for %dg (%d didn't fit - inventory full)", transaction.Npub, itemsAdded, transaction.ItemID, actualCost, transaction.Quantity-itemsAdded)
	} else {
		message = fmt.Sprintf("Bought %dx %s for %s gold", itemsAdded, item.Name, numfmt.Commas(actualCost))
		log.Printf("✅ Buy successful: %s bought %dx %s for %dg (IN MEMORY)", transaction.Npub, itemsAdded, transaction.ItemID, actualCost)
	}

	w.Header().Set("Content-Type", "application/json")
	out := map[string]any{
		"success":      true,
		"message":      message,
		"gold_spent":   actualCost,
		"new_gold":     playerGold - actualCost,
		"items_bought": itemsAdded,
	}
	for k, v := range questNewsFields(questsBefore, save) {
		out[k] = v
	}
	json.NewEncoder(w).Encode(out)
}

// Sell items to shop
func handleSellToShop(w http.ResponseWriter, r *http.Request) {
	var transaction types.ShopTransaction
	if err := json.NewDecoder(r.Body).Decode(&transaction); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "Invalid transaction data",
		})
		return
	}

	log.Printf("💰 Processing sell: %s selling %dx %s to %s", transaction.Npub, transaction.Quantity, transaction.ItemID, transaction.MerchantID)

	sessionMgr := session.GetSessionManager()

	// Get session from memory (not disk!)
	session, err := sessionMgr.GetSession(transaction.Npub, transaction.SaveID)
	if err != nil {
		log.Printf("❌ Session not found: %v", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "Session not found",
		})
		return
	}

	save := &session.SaveData

	// Get merchant data
	npcData, err := db.GetNPCByID(transaction.MerchantID)
	if err != nil {
		log.Printf("❌ Error loading merchant: %v", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "Merchant not found",
		})
		return
	}
	if !canTrade(session, transaction.MerchantID) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "They aren't here to trade.",
		})
		return
	}

	// Parse shop config
	configJSON, _ := json.Marshal(npcData.ShopConfig)
	var shopConfig types.ShopConfig
	json.Unmarshal(configJSON, &shopConfig)

	// Check if merchant buys items
	if !shopConfig.BuysItems {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "This merchant doesn't buy items",
		})
		return
	}

	if !shopBuys(shopConfig, transaction.ItemID) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "This specialty shop doesn't buy that type of item",
		})
		return
	}

	// Get item data for price
	item, err := db.GetItemByID(transaction.ItemID)
	if err != nil {
		log.Printf("❌ Error loading item: %v", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "Item not found",
		})
		return
	}

	// Calculate total value with charisma modifier (from session state)
	playerCharisma := getCharismaFromSession(transaction.Npub, transaction.SaveID)
	sellPrice := calculateSellPrice(item.Value, shopConfig, playerCharisma)
	totalValue := sellPrice * transaction.Quantity
	log.Printf("💰 Sell price calculation: base=%dg, shop_type=%s, CHA=%d, merchant_pays=%dg",
		item.Value, shopConfig.ShopType, playerCharisma, sellPrice)

	// Get merchant state to check current gold
	initialInventory := make([]world.MerchantInventoryItem, 0)
	for _, invItem := range shopConfig.Inventory {
		initialInventory = append(initialInventory, world.MerchantInventoryItem{
			ItemID:         invItem.ItemID,
			CurrentStock:   invItem.Stock,
			MaxStock:       invItem.MaxStock,
			RestockRate:    invItem.RestockRate,
			RestockMinutes: itemRestockMinutes(invItem),
		})
	}

	itemRestockInterval := 10
	if shopConfig.ItemRestockInterval > 0 {
		itemRestockInterval = shopConfig.ItemRestockInterval
	}

	goldRestockInterval := 30
	if shopConfig.GoldRestockInterval > 0 {
		goldRestockInterval = shopConfig.GoldRestockInterval
	}

	goldRegenInterval := 10
	if shopConfig.GoldRegenInterval != "" {
		goldRegenInterval = parseIntervalToMinutes(shopConfig.GoldRegenInterval)
	}

	merchantManager := world.GetMerchantManager()
	merchantState, _ := merchantManager.GetMerchantState(transaction.Npub, transaction.MerchantID, shopConfig.StartingGold, shopConfig.GoldRegenRate, initialInventory, itemRestockInterval, goldRestockInterval, goldRegenInterval)

	// Only items the server took onto the sell counter (stage_sell) can be
	// sold — the shop never pays for an item the player doesn't have.
	if transaction.Quantity <= 0 || session.SellStaged[transaction.ItemID] < transaction.Quantity {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "Put the item on the counter first",
		})
		return
	}
	// Food sells by freshness and gear by wear: each staged unit at its own
	// condition's share (the last ones staged go first), the same share the
	// counter quoted. The trader's purse is checked against what they'd
	// really pay.
	states := session.SellStagedState[transaction.ItemID]
	if len(states) > 0 {
		now := condition.Now(save)
		totalValue = 0
		for i := 0; i < transaction.Quantity; i++ {
			share := 100
			if j := len(states) - 1 - i; j >= 0 {
				share = condition.SellShare(transaction.ItemID, states[j], now)
			}
			totalValue += sellPrice * share / 100
		}
	}

	// Check merchant gold from state
	merchantGold := merchantState.CurrentGold
	if merchantGold < totalValue {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   fmt.Sprintf("Merchant doesn't have enough gold (needs %s, has %s)", numfmt.Commas(totalValue), numfmt.Commas(merchantGold)),
		})
		return
	}

	session.SellStaged[transaction.ItemID] -= transaction.Quantity
	if session.SellStaged[transaction.ItemID] == 0 {
		delete(session.SellStaged, transaction.ItemID)
	}
	for i := 0; i < transaction.Quantity && len(session.SellStagedState[transaction.ItemID]) > 0; i++ {
		popStagedState(session, transaction.ItemID)
	}

	// Add gold to player (using existing helper function)
	if err := character.AddGoldToInventory(save.Inventory, totalValue); err != nil {
		log.Printf("❌ Error adding gold to inventory: %v", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "Failed to add gold",
		})
		return
	}

	playerGold := gameutil.GetGoldQuantity(save)

	// Update encumbrance effects after selling items
	status.UpdateEncumbrancePenaltyEffects(save)

	// Update session in memory (not disk!)
	if err := sessionMgr.UpdateSession(transaction.Npub, transaction.SaveID, session.SaveData); err != nil {
		log.Printf("❌ Failed to update session: %v", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error":   "Failed to update session",
		})
		return
	}

	// Update merchant state (add stock, deduct gold paid to player)
	merchantManager.UpdateMerchantInventory(transaction.Npub, transaction.MerchantID, transaction.ItemID, transaction.Quantity, -totalValue)

	log.Printf("✅ Sell successful: %s sold %dx %s for %dg (IN MEMORY)", transaction.Npub, transaction.Quantity, transaction.ItemID, totalValue)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"success":     true,
		"message":     fmt.Sprintf("Sold %dx %s for %s gold", transaction.Quantity, item.Name, numfmt.Commas(totalValue)),
		"gold_earned": totalValue,
		"new_gold":    playerGold + totalValue,
		"items_sold":  transaction.Quantity,
	})
}

// addItemToInventory delegates to game/inventory package
func addItemToInventory(save *SaveFile, itemID string, quantity int) (int, error) {
	return inventory.AddItemToInventory(save, itemID, quantity)
}

// canTrade reports whether the player is with a merchant who's open for
// business: on duty where the player stands, or met on a POI walk (the hermit
// of Shadowmere). Trading from anywhere once let a player reach every
// merchant's gold at once.
func canTrade(sess *session.GameSession, merchantID string) bool {
	return npc.OnDuty(&sess.SaveData, merchantID, "open_shop") || metInPOI(sess, merchantID)
}

// ─── The sell counter ────────────────────────────────────────────────────────

// shopBuys reports whether a shop will buy an item: a specialty shop only buys
// what it stocks or carries one of its buys_tags.
func shopBuys(shopConfig types.ShopConfig, itemID string) bool {
	if shopConfig.ShopType != "specialty" {
		return true
	}
	for _, invItem := range shopConfig.Inventory {
		if invItem.ItemID == itemID {
			return true
		}
	}
	if len(shopConfig.BuysTags) == 0 {
		return false
	}
	it, err := db.GetItemByID(itemID)
	if err != nil || it == nil {
		return false
	}
	var tags []string
	_ = json.Unmarshal([]byte(it.Tags), &tags)
	return slices.ContainsFunc(shopConfig.BuysTags, func(t string) bool { return slices.Contains(tags, t) })
}

// handleStageSell takes an item out of the pack onto the sell counter. Given the
// merchant, it first refuses what they won't buy (the item stays in the pack)
// and answers with what they'll pay for it, the price the sale itself uses.
func handleStageSell(sess *session.GameSession, params map[string]any) (*types.GameActionResponse, error) {
	itemID, _ := params["item_id"].(string)
	qty := 1
	if q, ok := params["quantity"].(float64); ok && q > 0 {
		qty = int(q)
	}
	if itemID == "gold-piece" {
		return &types.GameActionResponse{Success: false, Message: "Gold is what they pay you in.", Color: "yellow"}, nil
	}
	price := -1
	if merchantID, _ := params["merchant_id"].(string); merchantID != "" {
		npcData, err := db.GetNPCByID(merchantID)
		if err != nil || npcData == nil {
			return &types.GameActionResponse{Success: false, Message: "Merchant not found"}, nil
		}
		configJSON, _ := json.Marshal(npcData.ShopConfig)
		var shopConfig types.ShopConfig
		json.Unmarshal(configJSON, &shopConfig)
		if !shopConfig.BuysItems {
			return &types.GameActionResponse{Success: false, Message: "This merchant doesn't buy items", Color: "yellow"}, nil
		}
		if !shopBuys(shopConfig, itemID) {
			return &types.GameActionResponse{Success: false, Message: "This shop doesn't buy that kind of item.", Color: "yellow"}, nil
		}
		it, err := db.GetItemByID(itemID)
		if err != nil || it == nil {
			return &types.GameActionResponse{Success: false, Message: "Item not found"}, nil
		}
		price = calculateSellPrice(it.Value, shopConfig, effects.Ability(&sess.SaveData, "charisma"))
	}
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	// The counter gets exactly what leaves the pack (a quantity of 0 once
	// staged one and removed none).
	paramsIface["quantity"] = float64(qty)
	resp, err := inventory.HandleRemoveFromInventoryAction(&sess.SaveData, paramsIface)
	if err != nil || resp == nil || !resp.Success {
		return resp, err
	}
	if sess.SellStaged == nil {
		sess.SellStaged = map[string]int{}
	}
	sess.SellStaged[itemID] += qty
	if st, ok := resp.Data["state"].(map[string]interface{}); ok && st != nil {
		if sess.SellStagedState == nil {
			sess.SellStagedState = map[string][]map[string]interface{}{}
		}
		sess.SellStagedState[itemID] = append(sess.SellStagedState[itemID], st)
		// The quote is what the sale will pay for this one: worn gear and
		// stale food go for their share, as the sale itself counts them.
		if price > 0 {
			price = price * condition.SellShare(itemID, st, condition.Now(&sess.SaveData)) / 100
		}
	}
	resp.Data = nil
	if price >= 0 {
		resp.Data = map[string]interface{}{"price": price}
	}
	return resp, nil
}

// popStagedState takes the condition of the last staged unit of an item
// (nil when it has none).
func popStagedState(sess *session.GameSession, itemID string) map[string]interface{} {
	states := sess.SellStagedState[itemID]
	if len(states) == 0 {
		return nil
	}
	st := states[len(states)-1]
	sess.SellStagedState[itemID] = states[:len(states)-1]
	if len(sess.SellStagedState[itemID]) == 0 {
		delete(sess.SellStagedState, itemID)
	}
	return st
}

// handleUnstageSell puts an item from the sell counter back in the pack, onto
// its stack where it fits. What the pack can't take stays on the counter.
func handleUnstageSell(sess *session.GameSession, params map[string]any) (*types.GameActionResponse, error) {
	itemID, _ := params["item_id"].(string)
	qty := 1
	if q, ok := params["quantity"].(float64); ok && q > 0 {
		qty = int(q)
	}
	if qty < 1 || sess.SellStaged[itemID] < qty {
		return &types.GameActionResponse{Success: false, Message: "That isn't on the counter"}, nil
	}
	back := returnStaged(sess, itemID, qty)
	if back < qty {
		return &types.GameActionResponse{Success: false, Message: "There's no room in your pack for that.", Color: "yellow"}, nil
	}
	return &types.GameActionResponse{Success: true, Message: fmt.Sprintf("Took back %dx %s", qty, itemDisplayName(itemID))}, nil
}

// returnStaged moves up to qty of an item from the sell counter into the pack
// (an item with condition one unit at a time, as it went) and returns how many
// went back.
func returnStaged(sess *session.GameSession, itemID string, qty int) int {
	qty = min(qty, sess.SellStaged[itemID])
	back := 0
	for back < qty && len(sess.SellStagedState[itemID]) > 0 {
		st := popStagedState(sess, itemID)
		if n, _ := inventory.AddItemWithState(&sess.SaveData, itemID, 1, st); n < 1 {
			sess.SellStagedState[itemID] = append(sess.SellStagedState[itemID], st)
			break
		}
		back++
	}
	if back < qty && len(sess.SellStagedState[itemID]) == 0 {
		n, _ := inventory.AddItemToInventory(&sess.SaveData, itemID, qty-back)
		back += n
	}
	if back > 0 {
		sess.SellStaged[itemID] -= back
		if sess.SellStaged[itemID] <= 0 {
			delete(sess.SellStaged, itemID)
		}
		status.UpdateEncumbrancePenaltyEffects(&sess.SaveData)
	}
	return back
}

// ReturnStagedSales puts everything on the sell counter back in the pack, so
// a save never captures items that were mid-sale. What the pack can't hold
// goes on the ground at the player's feet (theirs, like anything they drop),
// never nowhere.
func ReturnStagedSales(sess *session.GameSession) {
	for itemID, qty := range sess.SellStaged {
		qty -= returnStaged(sess, itemID, qty)
		for qty > 0 && len(sess.SellStagedState[itemID]) > 0 {
			sess.Ground.AddWithState(groundSpot(sess), itemID, 1, popStagedState(sess, itemID))
			qty--
		}
		if qty > 0 {
			sess.Ground.Add(groundSpot(sess), itemID, qty)
		}
	}
	sess.SellStaged = nil
	sess.SellStagedState = nil
}
