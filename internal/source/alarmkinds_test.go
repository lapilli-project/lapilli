package source

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
)

func TestAlarmKinds(t *testing.T) {
	if got, want := slices.Sorted(slices.Values(AlarmsKinds)), slices.Sorted(maps.Keys(alarmKinds)); !slices.Equal(got, want) {
		t.Fatalf("AlarmsKinds is %v, the kinds with an API %v", got, want)
	}
	for _, kind := range AlarmsKinds {
		k := alarmKinds[kind]
		if k.api == nil || k.rulesCloud == "" || AlarmsRulesCloud(kind) != k.rulesCloud {
			t.Errorf("%s: no API, or no name package rules knows it by", kind)
		}
	}
}

// Not firing is what lets an alarm be deleted: a kind that can't say errs.
func TestAlarmKindsThatCantSayWhetherOneFires(t *testing.T) {
	for _, kind := range []string{AlarmsAWS, AlarmsNewRelic, "unheard-of"} {
		a := &Alarms{Source: "x", Kind: kind}
		if firing, err := a.Fires(context.Background(), "id", nil); err == nil || firing {
			t.Errorf("%s: Fires is %v, %v, want an error", kind, firing, err)
		}
	}
}

func TestAlarmsOfAKindNotRead(t *testing.T) {
	ctx := context.Background()
	a := &Alarms{Source: "x", Kind: "unheard-of"}
	if err := a.OwnsID("id"); !errors.Is(err, ErrAlarmElsewhere) {
		t.Errorf("OwnsID: %v", err)
	}
	if _, err := a.Unit(ctx, "id", Creds{}); !errors.Is(err, ErrAlarmElsewhere) {
		t.Errorf("Unit: %v", err)
	}
	if _, _, err := a.Read(ctx); err == nil {
		t.Error("Read: no error")
	}
	if AlarmName(a.Kind, "id") != "" || AlarmsCredentials(a.Kind) != "" || AlarmsRulesCloud(a.Kind) != "" {
		t.Error("an unknown kind has facts")
	}
	nr := &Alarms{Source: "x", Kind: AlarmsNewRelic}
	if _, err := nr.Unit(ctx, "1", Creds{}); !errors.Is(err, errOnlyRead) {
		t.Errorf("New Relic's Unit: %v", err)
	}
}
