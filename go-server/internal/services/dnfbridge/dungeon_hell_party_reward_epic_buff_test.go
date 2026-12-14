package dnfbridge

import (
	"reflect"
	"testing"
)

func TestScaledEpicRarityThresholdsExpandsOnlyRarity4(t *testing.T) {
	values := []int64{0, 599000, 993000, 993000, 1000000, 1000000}
	original := append([]int64(nil), values...)
	widthsOf := func(scaled []int64) (rarity2, rarity4 int64) {
		rarity2 = scaled[2] - scaled[1]
		rarity4 = scaled[4] - scaled[3]
		return
	}
	for _, test := range []struct {
		multiplier     int64
		wantR2, wantR4 int64
	}{
		{10000, 394000, 7000},
		{15000, 390500, 10500},
		{20000, 387000, 14000},
	} {
		scaled := scaledEpicRarityThresholds(values, test.multiplier)
		r2, r4 := widthsOf(scaled)
		if r2 != test.wantR2 || r4 != test.wantR4 {
			t.Fatalf("multiplier %d: widths r2=%d r4=%d want %d/%d (%v)",
				test.multiplier, r2, r4, test.wantR2, test.wantR4, scaled)
		}
		if scaled[4] != 1000000 || scaled[5] != 1000000 {
			t.Fatalf("multiplier %d changed the coverage: %v", test.multiplier, scaled)
		}
	}
	if !reflect.DeepEqual(values, original) {
		t.Fatalf("source thresholds mutated: %v", values)
	}
	// A multiplier never shrinks the epic band, even when lower bands are empty.
	if got := scaledEpicRarityThresholds([]int64{1000000, 1000000, 1000000, 1000000, 1000000}, 20000); got[4] != 1000000 {
		t.Fatalf("empty lower bands: %v", got)
	}
}

func TestScaleEpicWindowWidthIsBounded(t *testing.T) {
	for _, test := range []struct {
		width, multiplier, want int64
	}{
		{16000, 10000, 16000},
		{16000, 15000, 24000},
		{16000, 20000, 32000},
		{0, 20000, 0},
		{700000, 20000, 1000000},
		{1000000, 20000, 1000000},
	} {
		if got := scaleEpicWindowWidth(test.width, test.multiplier); got != test.want {
			t.Fatalf("scale(%d,%d)=%d want %d", test.width, test.multiplier, got, test.want)
		}
	}
}

func TestEpicBuffMultiplierKeepsTheRandomStreamIdentical(t *testing.T) {
	t.Setenv(hellPartyRewardRarityOrderEnv, "")
	t.Setenv(hellPartyRewardRarityEnv, "")
	t.Setenv(abyssEpicWindowEnv, "")
	source := hellPartyRewardTestEquSource(hellPartyRewardRarityBandItems())
	request := hellPartyRewardRarityRequestForTest(t, source, 4096)
	const seed = uint32(20261209)

	request.rng = newCurrentDungeonDropLCG(seed)
	request.EpicDropMultiplierBP = 0
	base, err := hellPartyRewardRolls(request)
	if err != nil {
		t.Fatal(err)
	}
	baseSeed := request.rng.Seed()

	request.rng = newCurrentDungeonDropLCG(seed)
	request.EpicDropMultiplierBP = 20000
	boosted, err := hellPartyRewardRolls(request)
	if err != nil {
		t.Fatal(err)
	}
	boostedSeed := request.rng.Seed()

	if baseSeed != boostedSeed {
		t.Fatalf("multiplier changed the random stream: %d vs %d", baseSeed, boostedSeed)
	}
	if base.Rolls != boosted.Rolls || base.Misses != boosted.Misses || base.RarityRolls != boosted.RarityRolls {
		t.Fatalf("multiplier changed draws: rolls %d/%d misses %d/%d rarity %d/%d",
			base.Rolls, boosted.Rolls, base.Misses, boosted.Misses, base.RarityRolls, boosted.RarityRolls)
	}
	if base.EpicWindow != abyssEpicWindowDefault || boosted.EpicWindow != abyssEpicWindowDefault*2 {
		t.Fatalf("window not doubled: %d vs %d", base.EpicWindow, boosted.EpicWindow)
	}
	if boosted.EpicDropMultiplierBP != 20000 || base.EpicDropMultiplierBP != 10000 {
		t.Fatalf("multiplier not recorded: %d / %d", base.EpicDropMultiplierBP, boosted.EpicDropMultiplierBP)
	}
	if len(boosted.Selected) <= len(base.Selected) {
		t.Fatalf("doubled window did not land more epics: %d vs %d", len(base.Selected), len(boosted.Selected))
	}
}

func TestEpicChanceMultiplierOnlyWhenRarityIsSaturated(t *testing.T) {
	if epicRaritySaturated([]int64{0, 599000, 993000, 993000, 1000000, 1000000}) {
		t.Fatal("mixed rarity row reported as saturated")
	}
	if !epicRaritySaturated([]int64{0, 0, 0, 0, 1000000, 1000001}) {
		t.Fatal("all-epic rarity row not reported as saturated")
	}
	for _, test := range []struct {
		chance, multiplier, want int64
	}{
		{19, 10000, 19},
		{19, 15000, 29},
		{19, 20000, 39},
		{0, 20000, 1},
		{999, 20000, 1000},
		{1000, 20000, 1000},
		{19, 9000, 19},
	} {
		if got := scaleHitChanceThreshold(test.chance, test.multiplier); got != test.want {
			t.Fatalf("scaleChance(%d,%d)=%d want %d", test.chance, test.multiplier, got, test.want)
		}
	}
}

func TestNativeEpicBuffScalesChanceWhenRarityIsSaturated(t *testing.T) {
	source := hellPartyRewardTestEquSource(hellPartyRewardRarityBandItems())
	source[hellPartyRewardDropInfoPath] = "[drop prob count]\n2\n" +
		"[dungeon difficulty drop prob]\n" +
		"1 44 0 0 0 0 0 45 200 19 19 19 19 19\n" +
		"[basis of rarity dicision]\n" +
		"2 0 0 0 0 1000000 1000001 1000001 0 0 0 0 1000000 1000001 1000001\n" +
		"[item drop ref table]\n10 1 1 90 7 1\n"
	request := hellPartyRewardRarityRequestForTest(t, source, 255)
	const seed = uint32(20261209)

	request.rng = newCurrentDungeonDropLCG(seed)
	base, err := currentNativePVFHellReward(request)
	if err != nil {
		t.Fatal(err)
	}
	if base.Chance != 19 || base.RarityRolls != base.RarityDrawn[hellPartyRewardRarityEpic] {
		t.Fatalf("fixture is not all-epic: chance=%d drawn=%v rarityRolls=%d",
			base.Chance, base.RarityDrawn, base.RarityRolls)
	}

	request.rng = newCurrentDungeonDropLCG(seed)
	request.EpicDropMultiplierBP = 20000
	boosted, err := currentNativePVFHellReward(request)
	if err != nil {
		t.Fatal(err)
	}
	if boosted.Chance != 39 {
		t.Fatalf("chance = %d, want 39 (2x of 19)", boosted.Chance)
	}
	if boosted.RarityRolls <= base.RarityRolls {
		t.Fatalf("doubled hit chance did not hit more often: %d vs %d", base.RarityRolls, boosted.RarityRolls)
	}
}

func TestEpicBuffMultiplierRaisesNativeEpicDraws(t *testing.T) {
	source := hellPartyRewardTestEquSource(hellPartyRewardRarityBandItems())
	request := hellPartyRewardRarityRequestForTest(t, source, 255)
	const seed = uint32(20261209)

	request.rng = newCurrentDungeonDropLCG(seed)
	base, err := currentNativePVFHellReward(request)
	if err != nil {
		t.Fatal(err)
	}

	request.rng = newCurrentDungeonDropLCG(seed)
	request.EpicDropMultiplierBP = 20000
	boosted, err := currentNativePVFHellReward(request)
	if err != nil {
		t.Fatal(err)
	}

	// The native path consumes the selection roll only when the drawn rarity
	// has candidates, so once more epic rows are drawn the tail of the stream
	// legitimately shifts. What must hold is the same number of chance rolls and
	// a strictly higher epic draw share.
	if base.Rolls != boosted.Rolls {
		t.Fatalf("multiplier changed the number of chance rolls: %d vs %d", base.Rolls, boosted.Rolls)
	}
	if boosted.RarityDrawn[hellPartyRewardRarityEpic] <= base.RarityDrawn[hellPartyRewardRarityEpic] {
		t.Fatalf("doubled epic band did not draw more epics: %d vs %d",
			base.RarityDrawn[hellPartyRewardRarityEpic], boosted.RarityDrawn[hellPartyRewardRarityEpic])
	}
}

func TestHellPartyEpicDropRatePolicyParsesAndComposes(t *testing.T) {
	for _, test := range []struct {
		value string
		want  int64
	}{
		{"", 10000}, {"100", 10000}, {"150", 15000}, {"200", 20000},
		{"99", 10000}, {"1001", 10000}, {"abc", 10000}, {"0", 10000},
	} {
		t.Setenv(hellPartyEpicDropRateEnv, test.value)
		if got := hellPartyEpicDropRateMultiplierBP(); got != test.want {
			t.Fatalf("%q -> %d want %d", test.value, got, test.want)
		}
	}
	t.Setenv(hellPartyEpicDropRateEnv, "150")
	request := hellPartyRewardRequest{}
	if got := request.epicDropMultiplierBP(); got != 15000 {
		t.Fatalf("policy alone = %d", got)
	}
	request.EpicDropMultiplierBP = 20000
	if got := request.epicDropMultiplierBP(); got != 30000 {
		t.Fatalf("policy x potion = %d", got)
	}
	t.Setenv(hellPartyEpicDropRateEnv, "1000")
	if got := request.epicDropMultiplierBP(); got != 100000 {
		t.Fatalf("hard cap = %d", got)
	}
}
