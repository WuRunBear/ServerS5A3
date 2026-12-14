package dnfbridge

import (
	"fmt"
	"strings"

	"longheng.io/server/internal/modules/dnf/alignedcmd"
	"longheng.io/server/internal/modules/dnf/inventory"
)

// resolveEpicDropBuffPotion 只解析 `inventory.EpicDropBuffPotionIdentityFor`
// 白名单里的「史诗Buff药剂」，并把 .stk 原文逐项读回成可审计的定义。
//
// 非白名单 ID / 不在 stackable.lst / 文档读不到：返回 nil（"这一行不归我管"），
// 由通用判据继续 fail-closed。只有目录或文档真的出错才返回 error。
//
// 倍率来自 inventory 的受控策略表，**不**从客户端请求或 PVF 文本里读。
func resolveEpicDropBuffPotion(c *pvfDungeonDropCatalog, id int64) (*alignedcmd.EpicDropBuffDefinition, error) {
	identity, known := inventory.EpicDropBuffPotionIdentityFor(id)
	if !known {
		return nil, nil
	}
	if c == nil || c.source == nil {
		return nil, errDungeonDropSourceRequired
	}
	d, err := c.ResolveItem(uint32(id))
	if err != nil || d.Kind != dungeonDropItemStackable {
		return nil, nil
	}
	if !strings.EqualFold(strings.ReplaceAll(d.PVFPath, "\\", "/"), identity.PVFPath) {
		return nil, fmt.Errorf("epic buff potion %d: unexpected PVF path %q", id, d.PVFPath)
	}
	if currentUpgradeRateBuffStackableToken(d.StackableType) != "[expert town potion]" || d.ActionType != "" {
		return nil, fmt.Errorf("epic buff potion %d: unsupported stackable identity", id)
	}
	doc, err := parseDungeonCardPVFDocument(c.source, d.PVFPath)
	if err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, fmt.Errorf("epic buff potion %d: PVF document unavailable", id)
	}
	// 只承认这两件道具实际拥有的段；新出现的效果/材料/限制段一律拒绝，
	// 不扣道具也不忽略。
	allowed := map[string]bool{}
	for _, key := range []string{
		"name", "explain", "flavor text", "grade", "rarity", "usable job", "/usable job",
		"attach type", "minimum level", "cool time", "icon", "icon mark", "move wav",
		"stackable type", "cooltime maintenance", "effect maintenance",
		"stat change duration", "item category", "/item category",
		"action usable place", "/action usable place", "expiration date",
		// 490005778 独有
		"stack limit", "usable period", "cooltime group",
	} {
		allowed[key] = true
	}
	seen := map[string]bool{}
	for _, section := range doc.Sections {
		key := normalizeMagicBoxSectionName(section.Name)
		if !allowed[key] || seen[key] {
			return nil, fmt.Errorf("epic buff potion %d: unhandled/duplicate field %s", id, key)
		}
		seen[key] = true
	}
	level, levelOK := doc.Int("minimum level")
	cool, coolOK := doc.Int("cool time")
	duration, durationOK := doc.Int("stat change duration")
	jobs, _ := doc.Text("usable job")
	places := doc.Texts("action usable place")
	targets := doc.Texts("stat change duration")
	if !levelOK || level != 1 || !coolOK || cool != identity.CooldownMillis ||
		!durationOK || duration != identity.DurationMillis ||
		strings.Trim(jobs, "` \r\n\t") != "[all]" ||
		len(targets) != 1 || targets[0] != "myself" ||
		!containsText(places, "[village]") || !containsText(places, "[seria room]") {
		return nil, fmt.Errorf("epic buff potion %d: unsupported effect contract", id)
	}
	return &alignedcmd.EpicDropBuffDefinition{
		ExpirationDate: d.ExpirationDate,
		ItemID:         id,
		PVFPath:        d.PVFPath,
		DurationMillis: duration,
		MultiplierBP:   identity.MultiplierBP,
		CooldownMillis: cool,
	}, nil
}

func containsText(values []string, want string) bool {
	for _, value := range values {
		if strings.TrimSpace(strings.Trim(value, "`")) == want {
			return true
		}
	}
	return false
}
