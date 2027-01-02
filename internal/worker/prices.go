package worker

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Steamauto/Steamauto-go/internal/store"
)

func priceCents(v any) *int64 {
	raw := strings.ReplaceAll(strings.TrimLeft(strings.TrimSpace(strVal(v)), "¥￥"), ",", "")
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(n) || math.Abs(n) > 1e12 {
		return nil
	}
	cents := int64(math.Round(n * 100))
	return &cents
}

func normalizePrices(data map[string]any, rows []map[string]any) *store.Prices {
	p := &store.Prices{Market: priceCents(data["marketPriceTotal"]), Cost: priceCents(data["buyPriceTotal"]), Change: priceCents(data["profitAndLossTotal"])}
	for _, item := range rows {
		p.Items = append(p.Items, store.PriceItem{Name: strVal(item["commodityName"]), Market: priceCents(item["marketPrice"]), Cost: priceCents(item["assetBuyPrice"]), Change: priceCents(item["profitAndLossPrice"]), Rent: priceCents(item["rentPrice"])})
	}
	return p
}

// Reconcile the same sync's inventory by asset ID and rentals by template
// multiplicity. The aggregate endpoint supplies no rented asset IDs.
func validatedPrices(data map[string]any, rows, inventory, rentals []map[string]any) (*store.Prices, error) {
	total, err := strconv.Atoi(strVal(data["totalCount"]))
	if err != nil || total < 0 {
		return nil, errors.New("涨跌件数无效")
	}
	stock := map[string]bool{}
	for _, r := range inventory {
		id := strVal(r["SteamAssetId"])
		tpl, _ := r["TemplateInfo"].(map[string]any)
		price := priceCents(tpl["ShowMarkPrice"])
		stock[id] = price != nil && *price > 0
	}
	active := map[string]int{}
	seen := map[string]bool{}
	for _, r := range rentals {
		if store.CountsAsRented(strVal(r["orderStatusDesc"])) {
			id := firstNonEmpty(strVal(r["orderNo"]), strVal(r["orderId"]))
			if id == "" || seen[id] {
				return nil, errors.New("出租订单标识缺失或重复")
			}
			seen[id] = true
			ci, _ := r["commodityInfo"].(map[string]any)
			hash := strVal(ci["commodityHashName"])
			if hash == "" {
				return nil, errors.New("出租订单缺少款式")
			}
			active[hash]++
		}
	}
	p := normalizePrices(data, rows)
	// A template may span several groups. Report cumulative platform counts.
	reported := map[string]int{}
	var sum int64
	for i, r := range rows {
		item := &p.Items[i]
		own, e1 := strconv.Atoi(strVal(r["ownInventoryCount"]))
		rented, e2 := strconv.Atoi(strVal(r["rentedInventoryCount"]))
		merged, e3 := strconv.Atoi(strVal(r["assetMergeCount"]))
		list, _ := r["ownInventoryList"].([]any)
		if e1 != nil || e2 != nil || e3 != nil || own != len(list) || rented < 0 || merged <= 0 || merged != own+rented || merged > total || item.Market == nil || *item.Market < 0 {
			return nil, errors.New("涨跌分组件数或市价无效")
		}
		for _, v := range list {
			a, _ := v.(map[string]any)
			id := strVal(a["assetId"])
			if _, ok := stock[id]; !ok || id == "" {
				return nil, errors.New("自有资产标识重复或不匹配")
			}
			delete(stock, id)
		}
		hash := strVal(r["templateHashName"])
		reported[hash] += rented
		if active[hash] < reported[hash] {
			statuses := map[string]int{}
			for _, order := range rentals {
				ci, _ := order["commodityInfo"].(map[string]any)
				if strVal(ci["commodityHashName"]) == hash {
					statuses[strVal(order["orderStatusDesc"])]++
				}
			}
			return nil, fmt.Errorf("出租款式或件数与订单不符：款式 %q，订单 %d，平台 %d，状态 %v",
				hash, active[hash], reported[hash], statuses)
		}
		item.Own, item.Rented = own, rented
		p.Own += own
		p.Rented += rented
		sum += *item.Market * int64(merged)
	}
	for _, priced := range stock {
		if priced {
			return nil, errors.New("存在未纳入涨跌的有价库存")
		}
	}
	if p.Rented != len(seen) || p.Own+p.Rented != total {
		return nil, errors.New("涨跌件数或在租订单覆盖不完整")
	}
	if p.Market == nil || sum != *p.Market {
		return nil, errors.New("分组市价合计与平台汇总不符")
	}
	p.Aggregate = true
	p.Range = priceCents(data["profitAndLossRangeTotal"])
	return p, nil
}
