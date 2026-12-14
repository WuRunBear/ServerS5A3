// 「史诗Buff药剂」的服务端记账与史诗掉落倍率。
//
// 这一族在 PVF 里是 `[stackable type] [expert town potion]`，效果只由
// `[stat change duration]` 描述，没有 `[action type]`，也没有任何倍率参数：
//
//	490005778  `stackable/490005001/chn_490005778.stk`  1800 秒  「增加史诗掉落率」
//	490002458  `stackable/490002001/chn_490002458.stk`   600 秒  「史诗掉落率变为2倍」
//
// 厂商服务端把“药水是否激活”传进深渊奖励（`epicBuffPotionActive` →
// `ApplyEpicBuffPotionRarityReroll`），但本仓没有它的定义源。这里的倍率是
// **本仓策略**，不是厂商语义：PVF 只证明“这是一瓶有时限的深渊史诗增益”，
// 30 分钟版没有数字，按 1.5 倍，10 分钟版 PVF 明写 2 倍，按 2 倍。
// 逐 ID 的身份（路径/持续时间/冷却）在 `epicDropBuffPotions` 里固定，
// 不按名字或 `[expert town potion]` 整族放行。
//
// # 存在哪里
//
// 角色记录 `Stats`（`dnf_character_stats` 的额外键）：
//
//	epic_drop_buff_until_ms        生效中的最晚到期时间（毫秒）
//	epic_drop_buff_multiplier_bp   生效中的最高倍率（万分比，15000 = ×1.5）
//	epic_drop_buff_item_id         生效中的来源道具（取证用）
//	epic_drop_buff_source_<id>_until_ms / _multiplier_bp   每个来源一行
//
// 与成功率 buff 药水同一套口径：记账在 op44 的角色资产事务里完成，
// “药水被扣掉”和“buff 被记上”要么一起成立、要么一起不成立。
//
// # 叠加规则
//
// 同一时间只保留一个来源：已有同级或更强的史诗 buff 时，op44 owner 直接拒绝
// （不扣道具、不叠乘、不延长）；更强的新药剂可以升级现有 buff。到期后各来源独立清理。
//
// # 开关
//
//	DNFBRIDGE_ITEM_EPIC_BUFF_POTION_USE
//	  未设置 / 空 / 其它任意值 = 默认档：本族两个已证实 ID 可用，倍率生效。
//	  legacy / off / 0 / false / disabled = 回退档：重新落回 fail-closed
//	  （op44 只回 error_code=13），已记的 buff 也不参与掉落。
package inventory

import (
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"longheng.io/server/internal/modules/dnf/alignedcmd"
	dnfrepo "longheng.io/server/internal/modules/dnf/repository"
)

const (
	// EpicDropBuffMultiplierScale 是倍率的万分比刻度：10000 = ×1.0。
	EpicDropBuffMultiplierScale = int64(10000)

	// EpicDropBuffPotionUseEnv 是这一族的开关。
	EpicDropBuffPotionUseEnv = "DNFBRIDGE_ITEM_EPIC_BUFF_POTION_USE"

	epicDropBuffUntilKey      = "epic_drop_buff_until_ms"
	epicDropBuffMultiplierKey = "epic_drop_buff_multiplier_bp"
	epicDropBuffItemKey       = "epic_drop_buff_item_id"
	epicDropBuffSourcePrefix  = "epic_drop_buff_source_"
)

// EpicDropBuffPotionIdentity 是本仓承认的一件史诗Buff药剂的固定身份。
// PVF 路径、持续时间、倍率与冷却都必须逐项对上，缺一项就拒绝。
type EpicDropBuffPotionIdentity struct {
	ItemID         int64
	PVFPath        string
	DurationMillis int64
	MultiplierBP   int64
	CooldownMillis int64
}

// epicDropBuffPotions 是本仓的受控白名单。新增一件必须同时有真实 PVF 证据
// （路径、[stat change duration]、[cool time]）与说明其倍率来源的记录。
var epicDropBuffPotions = []EpicDropBuffPotionIdentity{
	{
		ItemID:         490005778,
		PVFPath:        "stackable/490005001/chn_490005778.stk",
		DurationMillis: 1800000,
		MultiplierBP:   50000, // 本仓策略：30 分钟版，PVF 只写“增加”；操作员 2026-12-12 定为 5 倍
		CooldownMillis: 1800000,
	},
	{
		ItemID:         490002458,
		PVFPath:        "stackable/490002001/chn_490002458.stk",
		DurationMillis: 600000,
		MultiplierBP:   20000, // PVF [explain] 明写“变为2倍”
		CooldownMillis: 600000,
	},
}

// EpicDropBuffPotionIdentityFor 查一件道具是否属于白名单。
func EpicDropBuffPotionIdentityFor(itemID int64) (EpicDropBuffPotionIdentity, bool) {
	for _, identity := range epicDropBuffPotions {
		if identity.ItemID == itemID {
			return identity, true
		}
	}
	return EpicDropBuffPotionIdentity{}, false
}

// currentEpicDropBuffPotionRollback 报告是否回退到“这一族不可用”的旧行为。
func currentEpicDropBuffPotionRollback() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EpicDropBuffPotionUseEnv))) {
	case "legacy", "off", "0", "false", "disabled":
		return true
	default:
		return false
	}
}

// EpicDropBuffCooldownKey 是某件药水的冷却记账键（毫秒时间戳）。
func EpicDropBuffCooldownKey(itemID int64) string {
	return "epic_drop_buff_" + strconv.FormatInt(itemID, 10) + "_next_ms"
}

type epicDropBuffSource struct {
	key        string
	item       uint32
	multiplier int64
	end        time.Time
}

func epicDropBuffSources(stats map[string]int64) []epicDropBuffSource {
	var sources []epicDropBuffSource
	for key, untilMs := range stats {
		if !strings.HasPrefix(key, epicDropBuffSourcePrefix) || !strings.HasSuffix(key, "_until_ms") {
			continue
		}
		source := strings.TrimSuffix(key, "_until_ms")
		id, err := strconv.ParseUint(strings.TrimPrefix(source, epicDropBuffSourcePrefix), 10, 32)
		if err != nil {
			id = 0
		}
		sources = append(sources, epicDropBuffSource{
			key:        source,
			item:       uint32(id),
			multiplier: stats[source+"_multiplier_bp"],
			end:        time.UnixMilli(untilMs),
		})
	}
	return sources
}

func strongestEpicDropBuff(sources []epicDropBuffSource, now time.Time) (best epicDropBuffSource, expired bool) {
	for _, source := range sources {
		if !source.end.After(now) {
			expired = true
			continue
		}
		if best.key == "" || source.multiplier > best.multiplier ||
			source.multiplier == best.multiplier && (source.end.After(best.end) ||
				source.end.Equal(best.end) && source.item > best.item) {
			best = source
		}
	}
	return best, expired
}

// EpicDropBuffActive 返回当前生效的史诗掉落倍率（万分比）、来源道具与到期时间。
// 开关回退或没有生效中的 buff 时返回零值。
func EpicDropBuffActive(c dnfrepo.CharacterRecord, now time.Time) (itemID uint32, until time.Time, multiplierBP int64) {
	if currentEpicDropBuffPotionRollback() {
		return 0, time.Time{}, 0
	}
	best, _ := strongestEpicDropBuff(epicDropBuffSources(c.Stats), now)
	if best.key == "" || best.multiplier <= EpicDropBuffMultiplierScale {
		return 0, time.Time{}, 0
	}
	return best.item, best.end, best.multiplier
}

// EpicDropBuffDeadlines 返回**生效中的那个来源**与到期时间（与
// EpicDropBuffActive 同口径，最多一行），并报告是否需要加锁重读清理过期行。
func EpicDropBuffDeadlines(c dnfrepo.CharacterRecord, now time.Time) (map[uint32]time.Time, bool) {
	best, stale := strongestEpicDropBuff(epicDropBuffSources(c.Stats), now)
	if best.key == "" {
		return nil, stale
	}
	return map[uint32]time.Time{best.item: best.end}, stale
}

// PruneExpiredEpicDropBuffs 必须在角色资产事务内对已加锁的记录调用。
func PruneExpiredEpicDropBuffs(c dnfrepo.CharacterRecord, now time.Time) bool {
	sources := epicDropBuffSources(c.Stats)
	best, expired := strongestEpicDropBuff(sources, now)
	if !expired {
		return false
	}
	for _, source := range sources {
		if source.end.After(now) {
			continue
		}
		delete(c.Stats, source.key+"_until_ms")
		delete(c.Stats, source.key+"_multiplier_bp")
	}
	if best.key == "" {
		delete(c.Stats, epicDropBuffUntilKey)
		delete(c.Stats, epicDropBuffMultiplierKey)
		delete(c.Stats, epicDropBuffItemKey)
	} else {
		c.Stats[epicDropBuffUntilKey] = best.end.UnixMilli()
		c.Stats[epicDropBuffMultiplierKey] = best.multiplier
		c.Stats[epicDropBuffItemKey] = int64(best.item)
	}
	return true
}

// recordEpicDropBuff 写入一个来源并把摘要刷新为最强来源。
// 调用方已经拒绝“已有生效 buff”的重复使用，这里仍按最强来源收敛，绝不叠乘。
func recordEpicDropBuff(c *dnfrepo.CharacterRecord, definition alignedcmd.EpicDropBuffDefinition, now time.Time) (int64, int64, bool) {
	if c == nil || definition.ItemID <= 0 || definition.ItemID > math.MaxUint32 ||
		definition.DurationMillis <= 0 || definition.MultiplierBP <= EpicDropBuffMultiplierScale {
		return 0, 0, false
	}
	if c.Stats == nil {
		c.Stats = make(map[string]int64)
	}
	PruneExpiredEpicDropBuffs(*c, now)
	source := epicDropBuffSourcePrefix + strconv.FormatInt(definition.ItemID, 10)
	end := time.UnixMilli(now.UnixMilli() + definition.DurationMillis)
	c.Stats[source+"_until_ms"] = end.UnixMilli()
	c.Stats[source+"_multiplier_bp"] = definition.MultiplierBP
	best, _ := strongestEpicDropBuff(epicDropBuffSources(c.Stats), now)
	if best.key == "" {
		return 0, 0, false
	}
	c.Stats[epicDropBuffUntilKey] = best.end.UnixMilli()
	c.Stats[epicDropBuffMultiplierKey] = best.multiplier
	c.Stats[epicDropBuffItemKey] = int64(best.item)
	return best.end.UnixMilli(), best.multiplier, true
}

// scaleEpicDropProbability 把倍率应用到一次概率上（万分比，向上取整，封顶 max）。
// multiplierBP <= 10000 时原值返回；倍率只增不减，绝不吞掉原概率。
func scaleEpicDropProbability(value, multiplierBP, maxValue int64) int64 {
	if value <= 0 || multiplierBP <= EpicDropBuffMultiplierScale {
		return value
	}
	scaled := (value*multiplierBP + EpicDropBuffMultiplierScale - 1) / EpicDropBuffMultiplierScale
	if maxValue > 0 && scaled > maxValue {
		scaled = maxValue
	}
	return scaled
}
