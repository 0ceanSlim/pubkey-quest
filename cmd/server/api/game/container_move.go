package game

import "pubkey-quest/cmd/server/game/inventory"

// handleMoveInContainerAction rearranges a pouch's contents (move, swap, or
// top up a matching stack), as the pack can be rearranged.
func handleMoveInContainerAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	resp, err := inventory.HandleMoveInContainerAction(state, params)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color}, err
	}
	return nil, err
}
