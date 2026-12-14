package inventory

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"longheng.io/server/internal/modules/dnf/itemplacement"
	repo "longheng.io/server/internal/modules/dnf/repository"
)

// tryEpicDropBuffPotion 是「史诗Buff药剂」的专用 op44 owner。
//
// 它只接管 `epicDropBuffPotions` 白名单里的 ID，并要求运行时 PVF 给出的身份
// （路径、类型、持续时间、冷却）逐项与白名单一致；其余 `[expert town potion]`
// 仍走原来的 fail-closed 通用判据，绝不整族放行。
//
// 一次使用在同一角色资产事务里完成：扣 1 件 + 记 buff + 记冷却。
// 已有生效中的史诗 buff 时直接拒绝（不扣、不叠乘、不延长）。
func (o *Owner) tryEpicDropBuffPotion(ctx context.Context, cmd Command) (UseStackableResult, bool, error) {
	identity, known := EpicDropBuffPotionIdentityFor(int64(cmd.ItemTemplateID))
	if !known || currentEpicDropBuffPotionRollback() {
		return UseStackableResult{}, false, nil
	}
	if cmd.StackableUseProvenanceResolver == nil {
		return UseStackableResult{}, true, ErrUseStackableContractRequired
	}
	r, err := cmd.StackableUseProvenanceResolver(int64(cmd.ItemTemplateID))
	if err != nil {
		return UseStackableResult{}, true, err
	}
	d := r.EpicDropBuff
	if !r.Found || r.ItemID != int64(cmd.ItemTemplateID) || stackableTypeToken(r.StackableType) != "[expert town potion]" ||
		r.ActionType != "" || d == nil ||
		d.ItemID != int64(cmd.ItemTemplateID) || d.ItemID != r.ItemID || d.PVFPath != r.PVFPath ||
		d.DurationMillis != identity.DurationMillis || d.MultiplierBP != identity.MultiplierBP ||
		d.CooldownMillis != identity.CooldownMillis ||
		cmd.Operation != "use_stackable" || cmd.SourceListType != listTypeMain ||
		cmd.SourceInstanceValue == 0 || cmd.ReservedValue != 0 {
		return UseStackableResult{}, true, ErrUseStackableContractRequired
	}
	if o.assets == nil || o.characters == nil || o.inItemTransaction {
		return UseStackableResult{}, true, ErrCharacterAssetTxnRequired
	}
	now := cmd.ItemUsageNow.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	id := fmt.Sprintf("%d", cmd.SelectedCharacterID)
	var result UseStackableResult
	err = o.withinCharacterAssetTransaction(ctx, id, func(tx *Owner) error {
		c, found, e := tx.characters.Load(ctx, id)
		if e != nil {
			return e
		}
		if !found || c.CharacterID != id || cmd.AccountID == "" || c.AccountID != cmd.AccountID {
			return ErrCharacterRequired
		}
		if c.Level < 1 {
			return ErrUseStackableContractRequired
		}
		inv, found, e := tx.loadInventoryWithContainerState(ctx, id)
		if e != nil {
			return e
		}
		if !found {
			return ErrInventoryNotFound
		}
		// Any open main-inventory slot is acceptable: a consumable can sit
		// outside the 65..120 consumable page after a move and must still be
		// usable instead of failing silently.
		if !itemplacement.SlotOpen(listTypeMain, cmd.SourceSlotIndex, inv.ContainerState) {
			return ErrMoveSlotLocked
		}
		inv = repo.CloneInventory(inv)
		c = repo.CloneCharacter(c)
		key := slotKey(listTypeMain, cmd.SourceSlotIndex)
		stack, found := inv.Slots[key]
		if !found || stack.Count <= 0 || stack.Count > math.MaxInt32 {
			return ErrSlotNotFound
		}
		// The op44 instance field is the client's own object token: the
		// current client sends a fresh value per request (observed 7499,
		// 1910, 7148 ... for the same slot), not the server row identity.
		// The generic owner therefore only requires it to be nonzero and
		// echoes it in the ACK; identity comes from (list, slot, item id),
		// the account/character binding and the runtime-PVF contract.
		if stack.ItemID != d.ItemID || !strings.EqualFold(stack.Extra["item_kind"], "stackable") {
			return ErrItemMismatch
		}
		if isEquipmentLocked(stack) {
			return ErrItemLocked
		}
		if path := stack.Extra["pvf_path"]; path != "" && !strings.EqualFold(strings.ReplaceAll(path, "\\", "/"), d.PVFPath) {
			return ErrItemMismatch
		}
		expire := firstExtraInt(stack.Extra, 0, "expire_time", "expire_unix")
		if (!stack.ExpireAt.IsZero() && !now.Before(stack.ExpireAt)) || (expire > 0 && now.Unix() >= expire) ||
			(!d.ExpirationDate.IsZero() && !now.Before(d.ExpirationDate)) {
			return fmt.Errorf("epic buff potion source expired")
		}
		if c.Stats[EpicDropBuffCooldownKey(d.ItemID)] > now.UnixMilli() {
			return fmt.Errorf("epic buff potion cooldown active")
		}
		// One epic buff at a time, strongest wins: a weaker potion must not
		// waste itself over an active stronger one, but a stronger potion may
		// upgrade it. Never add the multipliers together.
		if best, _ := strongestEpicDropBuff(epicDropBuffSources(c.Stats), now); best.key != "" {
			if d.MultiplierBP <= best.multiplier {
				return ErrUseStackableContractRequired
			}
		}
		untilMs, multiplier, ok := recordEpicDropBuff(&c, *d, now)
		if !ok || multiplier <= EpicDropBuffMultiplierScale {
			return ErrUseStackableContractRequired
		}
		c.Stats[EpicDropBuffCooldownKey(d.ItemID)] = now.UnixMilli() + d.CooldownMillis
		previous := stack.Count
		stack.Count--
		if stack.Count == 0 {
			delete(inv.Slots, key)
		} else {
			updateStackRawAmount(&stack)
			inv.Slots[key] = stack
		}
		inv.UpdatedAt = now
		c.UpdatedAt = now
		if e = repo.SaveInventoryFields(ctx, tx.repo, inv, repo.InventoryFieldSlots); e != nil {
			return e
		}
		if e = repo.SaveCharacterFields(ctx, tx.characters, c, repo.CharacterFieldStats); e != nil {
			return e
		}
		result = UseStackableResult{
			CharacterID: id, AccountID: cmd.AccountID, ListType: listTypeMain,
			SlotIndex: cmd.SourceSlotIndex, InstanceValue: cmd.SourceInstanceValue,
			ItemID: stack.ItemID, PreviousCount: previous, RemainingCount: stack.Count, Changed: true,
			PVFPath: d.PVFPath, StackableType: r.StackableType,
			EpicDropBuffItemID: stack.ItemID, EpicDropBuffMultiplier: multiplier, EpicDropBuffUntilMs: untilMs,
		}
		return nil
	})
	if err != nil {
		return UseStackableResult{}, true, err
	}
	return result, true, nil
}
