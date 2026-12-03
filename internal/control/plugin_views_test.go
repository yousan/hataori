package control

import (
	"encoding/json"
	"math"
	"testing"
)

func TestPluginViewQueryAndGapContract(t *testing.T) {
	q := PluginViewQuery{Metric: "cpu_percent", From: 100, To: 220, Step: 60, Host: "local"}
	zero := 0.0
	d := PluginViewData{Metric: q.Metric, Unit: "percent", Status: "partial", Series: []PluginViewSeries{{Host: "local", Points: []PluginViewPoint{{At: 100, Value: &zero, Status: "ok"}, {At: 160, Status: "missing", Reason: "sample_missed"}, {At: 220, Status: "unsupported"}}}}}
	if err := d.Validate(q); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var got PluginViewData
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Series[0].Points[0].Value == nil || *got.Series[0].Points[0].Value != 0 || got.Series[0].Points[1].Value != nil {
		t.Fatal("gaps became numeric zero")
	}
	for _, mutate := range []func(*PluginViewData){
		func(x *PluginViewData) { x.Series = nil },
		func(x *PluginViewData) { x.Series[0].Points = nil },
		func(x *PluginViewData) { x.Metric = "another_metric" },
		func(x *PluginViewData) { x.Series[0].Host = "other" },
		func(x *PluginViewData) { x.Series[0].Points[1].Value = &zero },
		func(x *PluginViewData) { x.Series[0].Points[0].Value = nil },
		func(x *PluginViewData) { x.Series[0].Points[1].At = 161 },
		func(x *PluginViewData) { x.Series[0].Points[1].At = 100 },
		func(x *PluginViewData) { x.Reason = "https://secret.invalid/token" },
		func(x *PluginViewData) { v := math.Inf(1); x.Series[0].Points[0].Value = &v },
	} {
		var x PluginViewData
		if err := json.Unmarshal(b, &x); err != nil {
			t.Fatal(err)
		}
		mutate(&x)
		if x.Validate(q) == nil {
			t.Fatalf("accepted invalid series: %+v", x)
		}
	}
	for _, x := range []PluginViewQuery{
		{From: 0, To: MaxPluginViewRange + 1, Step: 600},
		{From: 0, To: MaxPluginViewRange, Step: 60},
		{From: 2, To: 1, Step: 1},
		{From: 0, To: 1, Step: 0},
		{Metric: "sum(cpu)", From: 0, To: 1, Step: 1},
	} {
		if x.Validate() == nil {
			t.Fatalf("unbounded query accepted: %+v", x)
		}
	}
	if err := (PluginViewQuery{From: 0, To: MaxPluginViewRange, Step: 600}).Validate(); err != nil {
		t.Fatal(err)
	}
}
