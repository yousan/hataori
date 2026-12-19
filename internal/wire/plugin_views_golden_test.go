package wire

import "github.com/yousan/hataori/internal/control"

var exampleView = control.PluginView{Plugin: "metrics", ID: "status", Audience: "owner", Title: control.PluginViewTitle{EN: "Status", JA: "状態"}, Metrics: []control.PluginViewMetric{{ID: "cpu_percent", Title: control.PluginViewTitle{EN: "CPU", JA: "CPU"}}}}
var exampleViewQuery = control.PluginViewQuery{Metric: "cpu_percent", From: 1800000000, To: 1800000120, Step: 60, Host: "local"}
var exampleViewZero = 0.0
var exampleViewData = control.PluginViewData{Metric: "cpu_percent", Unit: "percent", Status: "partial", Reason: "sample_missed", Series: []control.PluginViewSeries{{Host: "local", Points: []control.PluginViewPoint{{At: 1800000000, Value: &exampleViewZero, Status: "ok"}, {At: 1800000060, Value: nil, Status: "missing", Reason: "sample_missed"}}}}}
