package alignedcmd

import "time"

// EpicDropBuffDefinition is supplied only by the runtime PVF resolver for the
// two whitelisted 「史诗Buff药剂」 items. The multiplier is a server policy
// (inventory/epic_drop_buff.go), never a value read from the client packet.
type EpicDropBuffDefinition struct {
	ExpirationDate time.Time
	ItemID         int64
	PVFPath        string
	DurationMillis int64
	MultiplierBP   int64
	CooldownMillis int64
}
