package worker

import (
	"testing"

	"github.com/Steamauto/Steamauto-go/internal/store"
)

func TestPortfolioSummary(t *testing.T) {
	monitor, err := store.NewMonitorStore("")
	if err != nil {
		t.Fatal(err)
	}
	if monitor.Summary().Counts != nil {
		t.Fatal("unsynced data should not show zero counts")
	}
	monitor.SaveSnapshot("test", "库存", nil)
	if counts := monitor.Summary().Counts; counts == nil || *counts != (store.PortfolioCounts{}) {
		t.Fatalf("expected empty portfolio, got %v", counts)
	}

	save := func(kind string, raw ...map[string]any) {
		rows := make([]store.ItemRow, len(raw))
		for i, item := range raw {
			rows[i] = normalizePortfolioRow(kind, item)
		}
		monitor.SaveSnapshot("test", kind, rows)
	}
	save("库存",
		map[string]any{"SteamAssetId": 1, "Tradable": false},
		map[string]any{"SteamAssetId": 2, "Tradable": true},
		map[string]any{"SteamAssetId": 3, "Tradable": true},
		map[string]any{"SteamAssetId": 4, "Tradable": false},
		map[string]any{"SteamAssetId": 5, "Tradable": true},
		map[string]any{"SteamAssetId": 6, "Tradable": true, "AssetStatus": 1},
	)
	save("待租", map[string]any{"steamAssetId": "3"})
	save("零CD", map[string]any{"steamAssetId": "3"}, map[string]any{"steamAssetId": "4"})
	save("在售", map[string]any{"steamAssetId": "5"})
	save("出租",
		map[string]any{"commodityInfo": map[string]any{"steamAssetId": "4"}, "orderStatusDesc": "租赁中"},
		map[string]any{"steamAssetId": "2", "orderStatusDesc": "已完成"},
		map[string]any{"orderStatusDesc": "白玩中"},
		map[string]any{"orderStatusDesc": "出租中"},
		map[string]any{"orderStatusDesc": "归还中", "steamAssetId": "7"},
		map[string]any{"orderStatusDesc": "客服介入", "steamAssetId": "7"},
		map[string]any{"orderStatusDesc": "客服介入"},
		map[string]any{"orderStatusDesc": "客服仲裁"},
		map[string]any{"orderStatusDesc": "客服仲裁中"},
		map[string]any{"orderStatusDesc": "仲裁中"},
		map[string]any{"orderStatusDesc": "转交中", "steamAssetId": "8"},
		map[string]any{"orderStatusDesc": "转交中", "steamAssetId": "8"},
	)

	want := store.PortfolioCounts{Cooling: 1, Pending: 1, Listed: 1, Rented: 9}
	if got := monitor.Summary().Counts; got == nil || *got != want {
		t.Fatalf("counts = %+v, want %+v", got, want)
	}
}
