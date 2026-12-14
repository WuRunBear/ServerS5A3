package inventory

import (
	"testing"
	"time"

	"longheng.io/server/internal/modules/dnf/alignedcmd"
	dnfrepo "longheng.io/server/internal/modules/dnf/repository"
)

func TestEpicDropBuffLedgerKeepsStrongestSourceAndExpires(t *testing.T) {
	t.Setenv(EpicDropBuffPotionUseEnv, "")
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	c := dnfrepo.CharacterRecord{CharacterID: "77", Stats: map[string]int64{}}
	if id, _, bp := EpicDropBuffActive(c, now); id != 0 || bp != 0 {
		t.Fatalf("empty ledger active: id=%d bp=%d", id, bp)
	}
	untilMs, bp, ok := recordEpicDropBuff(&c, alignedcmd.EpicDropBuffDefinition{ItemID: 490002458, DurationMillis: 600000, MultiplierBP: 20000}, now)
	if !ok || bp != 20000 || untilMs != now.Add(10*time.Minute).UnixMilli() {
		t.Fatalf("record: ok=%t bp=%d until=%d", ok, bp, untilMs)
	}
	id, end, activeBP := EpicDropBuffActive(c, now.Add(time.Minute))
	if id != 490002458 || activeBP != 20000 || !end.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("active: id=%d bp=%d end=%s", id, activeBP, end)
	}
	// A weaker, shorter source never replaces the stronger one.
	if _, bp, ok = recordEpicDropBuff(&c, alignedcmd.EpicDropBuffDefinition{ItemID: 490005778, DurationMillis: 1800000, MultiplierBP: 15000}, now); !ok || bp != 20000 {
		t.Fatalf("weaker source won: ok=%t bp=%d", ok, bp)
	}
	if id, _, activeBP = EpicDropBuffActive(c, now.Add(time.Minute)); id != 490002458 || activeBP != 20000 {
		t.Fatalf("after weaker record: id=%d bp=%d", id, activeBP)
	}
	if id, _, activeBP = EpicDropBuffActive(c, now.Add(10*time.Minute)); id != 490005778 || activeBP != 15000 {
		t.Fatalf("after first expiry: id=%d bp=%d", id, activeBP)
	}
	if _, _, activeBP = EpicDropBuffActive(c, now.Add(30*time.Minute)); activeBP != 0 {
		t.Fatalf("expired buff still active: %d", activeBP)
	}
	if !PruneExpiredEpicDropBuffs(c, now.Add(30*time.Minute)) {
		t.Fatal("expired source was not pruned")
	}
	for key := range c.Stats {
		t.Fatalf("leftover ledger key %q", key)
	}
}

func TestEpicDropBuffRollbackDisablesEffect(t *testing.T) {
	now := time.Now().UTC()
	c := dnfrepo.CharacterRecord{Stats: map[string]int64{}}
	t.Setenv(EpicDropBuffPotionUseEnv, "")
	if _, _, ok := recordEpicDropBuff(&c, alignedcmd.EpicDropBuffDefinition{ItemID: 490002458, DurationMillis: 600000, MultiplierBP: 20000}, now); !ok {
		t.Fatal("record failed")
	}
	t.Setenv(EpicDropBuffPotionUseEnv, "legacy")
	if id, _, bp := EpicDropBuffActive(c, now); id != 0 || bp != 0 {
		t.Fatalf("rollback still active: id=%d bp=%d", id, bp)
	}
	t.Setenv(EpicDropBuffPotionUseEnv, "")
	if id, _, bp := EpicDropBuffActive(c, now); id != 490002458 || bp != 20000 {
		t.Fatalf("default not active: id=%d bp=%d", id, bp)
	}
}

func TestEpicDropBuffIdentityIsAnExactWhitelist(t *testing.T) {
	first, ok := EpicDropBuffPotionIdentityFor(490005778)
	if !ok || first.PVFPath != "stackable/490005001/chn_490005778.stk" || first.DurationMillis != 1800000 ||
		first.MultiplierBP != 50000 || first.CooldownMillis != 1800000 {
		t.Fatalf("490005778 identity: %+v ok=%t", first, ok)
	}
	second, ok := EpicDropBuffPotionIdentityFor(490002458)
	if !ok || second.PVFPath != "stackable/490002001/chn_490002458.stk" || second.DurationMillis != 600000 ||
		second.MultiplierBP != 20000 || second.CooldownMillis != 600000 {
		t.Fatalf("490002458 identity: %+v ok=%t", second, ok)
	}
	if _, ok := EpicDropBuffPotionIdentityFor(490000413); ok {
		t.Fatal("unlisted epic buff potion accepted")
	}
}

func TestScaleEpicDropProbabilityNeverLowersOrOverflows(t *testing.T) {
	for _, test := range []struct {
		value, multiplier, max, want int64
	}{
		{0, 20000, 1000000, 0},
		{16000, 10000, 1000000, 16000},
		{16000, 15000, 1000000, 24000},
		{16000, 20000, 1000000, 32000},
		{700000, 20000, 1000000, 1000000},
		{16000, 9000, 1000000, 16000},
	} {
		if got := scaleEpicDropProbability(test.value, test.multiplier, test.max); got != test.want {
			t.Fatalf("scale(%d,%d,%d)=%d want %d", test.value, test.multiplier, test.max, got, test.want)
		}
	}
}
