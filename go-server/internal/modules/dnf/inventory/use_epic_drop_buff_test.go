package inventory

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"longheng.io/server/internal/modules/dnf/alignedcmd"
	repo "longheng.io/server/internal/modules/dnf/repository"
	"longheng.io/server/internal/modules/dnf/repository/memory"
)

func epicDropBuffFixture(t *testing.T) (repo.Group, Command) {
	t.Helper()
	t.Setenv(EpicDropBuffPotionUseEnv, "")
	path := "stackable/490002001/chn_490002458.stk"
	g := memory.NewMemoryGroup()
	ctx := context.Background()
	saveTestCharacter(t, ctx, g, repo.CharacterRecord{CharacterID: "77", AccountID: "a", Level: 90, Stats: map[string]int64{"gold": 100}})
	saveTestInventory(t, ctx, g, repo.InventoryRecord{CharacterID: "77", Slots: map[string]repo.ItemStack{"0:87": {
		ItemID: 490002458, Count: 2,
		Extra: map[string]string{"item_kind": "stackable", "pvf_path": path, "instance_value": "123"},
	}}})
	r := alignedcmd.StackableUseProvenanceResolution{
		ItemID: 490002458, Found: true, PVFPath: path, StackableType: "[expert town potion]",
		EpicDropBuff: &alignedcmd.EpicDropBuffDefinition{
			ItemID: 490002458, PVFPath: path, DurationMillis: 600000, MultiplierBP: 20000, CooldownMillis: 600000,
		},
	}
	return g, Command{
		Operation: "use_stackable", SelectedCharacterID: 77, AccountID: "a",
		SourceSlotIndex: 87, SourceInstanceValue: 123, ItemTemplateID: 490002458,
		ItemUsageNow:                   time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC),
		StackableUseProvenanceResolver: func(int64) (alignedcmd.StackableUseProvenanceResolution, error) { return r, nil },
	}
}

func TestEpicDropBuffPotionCommitsDebitBuffAndCooldown(t *testing.T) {
	g, cmd := epicDropBuffFixture(t)
	o, _ := NewOwner(g)
	ctx := context.Background()
	result, err := o.UseStackable(ctx, cmd, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.RemainingCount != 1 || result.EpicDropBuffItemID != 490002458 ||
		result.EpicDropBuffMultiplier != 20000 || result.EpicDropBuffUntilMs != cmd.ItemUsageNow.Add(10*time.Minute).UnixMilli() {
		t.Fatalf("result %+v", result)
	}
	inv := loadTestInventory(t, ctx, g, "77")
	if inv.Slots["0:87"].Count != 1 {
		t.Fatalf("source not debited exactly once: %+v", inv.Slots["0:87"])
	}
	c, _, _ := g.Character.Load(ctx, "77")
	if id, _, bp := EpicDropBuffActive(c, cmd.ItemUsageNow.Add(time.Second)); id != 490002458 || bp != 20000 {
		t.Fatalf("buff not persisted: id=%d bp=%d", id, bp)
	}
	if c.Stats[EpicDropBuffCooldownKey(490002458)] != cmd.ItemUsageNow.Add(10*time.Minute).UnixMilli() {
		t.Fatalf("cooldown %d", c.Stats[EpicDropBuffCooldownKey(490002458)])
	}
	// A replay while the buff is active must not debit again.
	before := loadTestInventory(t, ctx, g, "77")
	if _, err := o.UseStackable(ctx, cmd, nil); err == nil {
		t.Fatal("replay accepted")
	}
	if after := loadTestInventory(t, ctx, g, "77"); !reflect.DeepEqual(before, after) {
		t.Fatal("replay debited")
	}
	// After both the buff and the cooldown expire the last copy is usable.
	cmd.ItemUsageNow = cmd.ItemUsageNow.Add(11 * time.Minute)
	if _, err := o.UseStackable(ctx, cmd, nil); err != nil {
		t.Fatal(err)
	}
	if inv = loadTestInventory(t, ctx, g, "77"); len(inv.Slots) != 0 {
		t.Fatalf("last copy not removed: %+v", inv.Slots)
	}
}

func TestEpicDropBuffPotionAcceptsClientInstanceToken(t *testing.T) {
	g, cmd := epicDropBuffFixture(t)
	// The current client sends its own per-request object token here, not the
	// server row identity; it must be echoed, not compared.
	cmd.SourceInstanceValue = 21217
	o, _ := NewOwner(g)
	result, err := o.UseStackable(context.Background(), cmd, nil)
	if err != nil || result.InstanceValue != 21217 || result.RemainingCount != 1 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestEpicDropBuffPotionUpgradesWeakerActiveBuff(t *testing.T) {
	g, cmd := epicDropBuffFixture(t)
	ctx := context.Background()
	c, _, _ := g.Character.Load(ctx, "77")
	if _, _, ok := recordEpicDropBuff(&c, alignedcmd.EpicDropBuffDefinition{ItemID: 490005778, DurationMillis: 1800000, MultiplierBP: 15000}, cmd.ItemUsageNow); !ok {
		t.Fatal("seed buff failed")
	}
	if err := g.Character.Save(ctx, c); err != nil {
		t.Fatal(err)
	}
	o, _ := NewOwner(g)
	if _, err := o.UseStackable(ctx, cmd, nil); err != nil {
		t.Fatal(err)
	}
	after, _, _ := g.Character.Load(ctx, "77")
	if id, _, bp := EpicDropBuffActive(after, cmd.ItemUsageNow.Add(time.Second)); id != 490002458 || bp != 20000 {
		t.Fatalf("upgrade not effective: id=%d bp=%d", id, bp)
	}
}

func TestEpicDropBuffPotionRejectionsPreserveAssets(t *testing.T) {
	for _, name := range []string{
		"missing_resolver", "resolver_error", "wrong_item", "wrong_path", "wrong_multiplier",
		"wrong_duration", "action_type", "active_buff", "cooldown", "locked", "expired",
		"wrong_list", "shared_effect", "rollback",
	} {
		t.Run(name, func(t *testing.T) {
			g, cmd := epicDropBuffFixture(t)
			ctx := context.Background()
			inv := loadTestInventory(t, ctx, g, "77")
			stack := inv.Slots["0:87"]
			c, _, _ := g.Character.Load(ctx, "77")
			path := stack.Extra["pvf_path"]
			base := alignedcmd.StackableUseProvenanceResolution{
				ItemID: 490002458, Found: true, PVFPath: path, StackableType: "[expert town potion]",
				EpicDropBuff: &alignedcmd.EpicDropBuffDefinition{ItemID: 490002458, PVFPath: path, DurationMillis: 600000, MultiplierBP: 20000, CooldownMillis: 600000},
			}
			resolution := base
			switch name {
			case "missing_resolver":
				cmd.StackableUseProvenanceResolver = nil
				stack.Extra["stackable_type"] = "[waste]"
				inv.Slots["0:87"] = stack
				_ = g.Inventory.Save(ctx, inv)
			case "resolver_error":
				cmd.StackableUseProvenanceResolver = func(int64) (alignedcmd.StackableUseProvenanceResolution, error) {
					return alignedcmd.StackableUseProvenanceResolution{}, errors.New("unavailable")
				}
			case "wrong_item":
				resolution.EpicDropBuff.ItemID++
				cmd.StackableUseProvenanceResolver = func(int64) (alignedcmd.StackableUseProvenanceResolution, error) { return resolution, nil }
			case "wrong_path":
				resolution.EpicDropBuff.PVFPath = "stackable/other.stk"
				cmd.StackableUseProvenanceResolver = func(int64) (alignedcmd.StackableUseProvenanceResolution, error) { return resolution, nil }
			case "wrong_multiplier":
				resolution.EpicDropBuff.MultiplierBP = 15000
				cmd.StackableUseProvenanceResolver = func(int64) (alignedcmd.StackableUseProvenanceResolution, error) { return resolution, nil }
			case "wrong_duration":
				resolution.EpicDropBuff.DurationMillis = 1800000
				cmd.StackableUseProvenanceResolver = func(int64) (alignedcmd.StackableUseProvenanceResolution, error) { return resolution, nil }
			case "action_type":
				resolution.ActionType = "[some action]"
				cmd.StackableUseProvenanceResolver = func(int64) (alignedcmd.StackableUseProvenanceResolution, error) { return resolution, nil }
			case "active_buff":
				if _, _, ok := recordEpicDropBuff(&c, alignedcmd.EpicDropBuffDefinition{ItemID: 490005778, DurationMillis: 1800000, MultiplierBP: 30000}, cmd.ItemUsageNow); !ok {
					t.Fatal("seed buff failed")
				}
			case "cooldown":
				c.Stats[EpicDropBuffCooldownKey(490002458)] = cmd.ItemUsageNow.Add(time.Minute).UnixMilli()
			case "locked":
				stack.Extra["equipment_lock_state"] = "1"
				inv.Slots["0:87"] = stack
				_ = g.Inventory.Save(ctx, inv)
			case "expired":
				stack.ExpireAt = cmd.ItemUsageNow
				inv.Slots["0:87"] = stack
				_ = g.Inventory.Save(ctx, inv)
			case "wrong_list":
				cmd.SourceListType = 1
			case "shared_effect":
				cmd.Operation = "use_shared_effect_item"
			case "rollback":
				t.Setenv(EpicDropBuffPotionUseEnv, "legacy")
			}
			if name == "active_buff" || name == "cooldown" {
				if err := g.Character.Save(ctx, c); err != nil {
					t.Fatal(err)
				}
			}
			before := loadTestInventory(t, ctx, g, "77")
			beforeCharacter, _, _ := g.Character.Load(ctx, "77")
			o, _ := NewOwner(g)
			if _, err := o.UseStackable(ctx, cmd, nil); err == nil {
				t.Fatal("rejection accepted")
			}
			after := loadTestInventory(t, ctx, g, "77")
			afterCharacter, _, _ := g.Character.Load(ctx, "77")
			if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(beforeCharacter, afterCharacter) {
				t.Fatal("rejection changed assets")
			}
		})
	}
}
