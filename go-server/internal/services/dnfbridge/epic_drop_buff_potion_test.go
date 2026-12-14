package dnfbridge

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"longheng.io/server/internal/modules/dnf/inventory"
	archive "longheng.io/server/internal/platform/pvf"
)

func epicDropBuffPotionDocument(coolTime, duration int64, extra string) string {
	return "[name]\n`史诗Buff药剂`\n" +
		"[explain]\n`使用后， 深渊派对里的史诗装备掉落率变为2倍。`\n" +
		"[flavor text]\n`fixture`\n[grade]\n1\n[rarity]\n3\n" +
		"[usable job]\n`[all]`\n[/usable job]\n[attach type]\n`[account]`\n" +
		"[minimum level]\n1\n[cool time]\n" + strconv.FormatInt(coolTime, 10) + "\n" +
		"[icon]\n`Item/stackable/consumption_cn.img` 349\n[icon mark]\n`Item/IconMark.img` 34\n" +
		"[move wav]\n`POTION_TOUCH`\n[stackable type]\n`[expert town potion]` 0\n" +
		"[cooltime maintenance]\n1 1 1\n[effect maintenance]\n1 1 1 1\n" +
		"[stat change duration]\n" + strconv.FormatInt(duration, 10) + " `myself`\n" +
		"[item category]\n`event`\n[/item category]\n" +
		"[action usable place]\n`[village]` `[seria room]`\n[/action usable place]\n" + extra
}

func epicDropBuffPotionSource(t *testing.T, id, coolTime, duration int64, extra string) *pvfDungeonDropCatalog {
	t.Helper()
	identity, ok := inventory.EpicDropBuffPotionIdentityFor(id)
	if !ok {
		t.Fatalf("%d is not whitelisted", id)
	}
	relative := strings.TrimPrefix(identity.PVFPath, "stackable/")
	source := dungeonDropCatalogTestSource{
		"monster/monster.lst":     "",
		"equipment/equipment.lst": "",
		"stackable/stackable.lst": strconv.FormatInt(id, 10) + " `" + relative + "`\n",
		identity.PVFPath:          epicDropBuffPotionDocument(coolTime, duration, extra),
	}
	catalog, err := newPVFDungeonDropCatalog(source)
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	return catalog
}

func TestResolveEpicDropBuffPotionMatchesWhitelistedIdentity(t *testing.T) {
	for _, id := range []int64{490002458, 490005778} {
		identity, _ := inventory.EpicDropBuffPotionIdentityFor(id)
		extra := ""
		if id == 490005778 {
			extra = "[stack limit]\n1\n[usable period]\n15\n[cooltime group]\n251\n"
		}
		catalog := epicDropBuffPotionSource(t, id, identity.CooldownMillis, identity.DurationMillis, extra)
		definition, err := resolveEpicDropBuffPotion(catalog, id)
		if err != nil || definition == nil {
			t.Fatalf("%d: definition=%+v err=%v", id, definition, err)
		}
		if definition.ItemID != id || definition.PVFPath != identity.PVFPath ||
			definition.DurationMillis != identity.DurationMillis ||
			definition.MultiplierBP != identity.MultiplierBP ||
			definition.CooldownMillis != identity.CooldownMillis {
			t.Fatalf("%d: %+v", id, definition)
		}
	}
}

func TestResolveEpicDropBuffPotionRejectsChangedIdentity(t *testing.T) {
	for _, test := range []struct {
		name     string
		cool     int64
		duration int64
		extra    string
	}{
		{name: "wrong duration", cool: 600000, duration: 599000},
		{name: "wrong cooldown", cool: 600001, duration: 600000},
		{name: "action type", cool: 600000, duration: 600000, extra: "[action type]\n`[some action]`\n[/action type]\n"},
		{name: "new effect section", cool: 600000, duration: 600000, extra: "[upgrade prob increase]\n10000\n"},
		{name: "material cost", cool: 600000, duration: 600000, extra: "[need material]\n100 1\n[/need material]\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			catalog := epicDropBuffPotionSource(t, 490002458, test.cool, test.duration, test.extra)
			if definition, err := resolveEpicDropBuffPotion(catalog, 490002458); err == nil || definition != nil {
				t.Fatalf("accepted: definition=%+v err=%v", definition, err)
			}
		})
	}
}

func TestResolveEpicDropBuffPotionOnlyWhitelisted(t *testing.T) {
	if definition, err := resolveEpicDropBuffPotion(nil, 490000413); definition != nil || err != nil {
		t.Fatalf("unlisted id: definition=%+v err=%v", definition, err)
	}
}

func TestEpicDropBuffProjectsToNativeItemEffect174(t *testing.T) {
	now := experiencePotionProjectionTestNow()
	f := newExperiencePotionProjectionTestFixture(t, 19, 1, map[string]int64{
		"epic_drop_buff_source_490002458_until_ms":      now.Add(90 * time.Second).UnixMilli(),
		"epic_drop_buff_source_490002458_multiplier_bp": 20000,
	})
	f.send(t)
	packets := experiencePotionProjectionTestPackets(t, f.conn)
	if len(packets) != 1 {
		t.Fatalf("packets = %d, want one op174", len(packets))
	}
	assertExperiencePotionProjectionRows(t, decodeExperiencePotionProjection174(t, packets[0]),
		experiencePotionProjectionTestRow{itemID: 490002458, remaining: 90})

	// An expired source is pruned and removes the native row instead of
	// keeping a stale icon.
	f.replaceCurrentStats(t, map[string]int64{
		"epic_drop_buff_source_490002458_until_ms":      now.Add(-time.Second).UnixMilli(),
		"epic_drop_buff_source_490002458_multiplier_bp": 20000,
	})
	f.send(t)
	packets = experiencePotionProjectionTestPackets(t, f.conn)
	if len(packets) != 1 {
		for _, packet := range packets {
			t.Logf("class=%d msg=%d body=%x", packet.Header.Classification, packet.Header.MsgID, packet.Body)
		}
		t.Fatalf("expiry packets = %d, want one op174 removal", len(packets))
	}
	if rows := decodeExperiencePotionProjection174(t, packets[0]); len(rows) != 1 || rows[0] != (experiencePotionProjectionTestRow{itemID: 490002458}) {
		t.Fatalf("expiry rows = %+v", rows)
	}
	character, _, _ := f.repositories.Character.Load(t.Context(), "19")
	if len(character.Stats) != 0 {
		t.Fatalf("expired ledger was not pruned: %v", character.Stats)
	}
}

func TestEpicDropBuffPotionRealPVF(t *testing.T) {
	path := os.Getenv("DNFBRIDGE_REAL_PVF_SMOKE")
	if path == "" {
		t.Skip("requires paired runtime PVF")
	}
	a, err := archive.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := newPVFDungeonDropCatalog(a)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{490002458, 490005778} {
		identity, _ := inventory.EpicDropBuffPotionIdentityFor(id)
		resolution, err := resolveCurrentStackableUseProvenance(c, id)
		if err != nil {
			t.Fatalf("%d: %v", id, err)
		}
		d := resolution.EpicDropBuff
		if !resolution.Found || d == nil || d.ItemID != id || d.PVFPath != identity.PVFPath ||
			d.DurationMillis != identity.DurationMillis || d.MultiplierBP != identity.MultiplierBP {
			t.Fatalf("%d: resolution=%+v definition=%+v", id, resolution, d)
		}
	}
	// The same family must stay closed for an unlisted epic-buff variant.
	other, err := resolveCurrentStackableUseProvenance(c, 490000413)
	if err != nil {
		t.Fatal(err)
	}
	if other.EpicDropBuff != nil {
		t.Fatalf("unlisted 490000413 got an epic buff definition: %+v", other.EpicDropBuff)
	}
}
