package worker

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Steamauto/Steamauto-go/internal/config"
	"github.com/Steamauto/Steamauto-go/internal/logger"
	"github.com/Steamauto/Steamauto-go/internal/uu"
)

type salePriceEntry struct {
	price    float64
	cachedAt time.Time
}

func (m *Manager) runUUAutoSell(ctx context.Context) {
	cfg := m.cfgStore.Get().UUAutoSell
	m.log.Info("UUAutoSell", "悠悠有品自动上架出售任务已启动 (每日 %s 上架 / 每 %d 分钟改价)", cfg.RunTime, cfg.Interval)

	priceCache := make(map[int64]salePriceEntry)
	buyPriceCache := make(map[int64]float64)

	if !sleepCtx(ctx, 15*time.Second) {
		return
	}
	if err := m.doAutoSell(ctx, cfg, priceCache, buyPriceCache); errors.Is(err, uu.ErrLoginExpired) {
		return
	}

	lastSellDate := ""
	nextPriceChange := time.Now().Add(time.Duration(cfg.Interval) * time.Minute)

	for {
		if !sleepCtx(ctx, 15*time.Second) {
			return
		}
		now := time.Now()
		today := now.Format("2006-01-02")
		if now.Format("15:04") == cfg.RunTime && lastSellDate != today {
			lastSellDate = today
			if err := m.doAutoSell(ctx, cfg, priceCache, buyPriceCache); errors.Is(err, uu.ErrLoginExpired) {
				return
			}
		}
		if now.After(nextPriceChange) {
			nextPriceChange = now.Add(time.Duration(cfg.Interval) * time.Minute)
			if err := m.doAutoSellChangePrice(ctx, cfg, priceCache, buyPriceCache); errors.Is(err, uu.ErrLoginExpired) {
				return
			}
		}
	}
}

func (m *Manager) calcMarketSalePrice(cache map[int64]salePriceEntry, templateID int64) (float64, error) {
	if entry, ok := cache[templateID]; ok && time.Since(entry.cachedAt) <= 5*time.Minute {
		return entry.price, nil
	}
	rows, err := m.uu.GetMarketSaleList(templateID, 10)
	if err != nil {
		return 0, err
	}
	var prices []float64
	for _, r := range rows {
		if p := toFloat(r["price"]); p > 0 {
			prices = append(prices, p)
		}
	}
	if len(prices) == 0 {
		return 0, nil
	}
	sort.Float64s(prices)
	salePrice := prices[0]
	if len(prices) > 1 && prices[1] >= prices[0]*1.05 {
		salePrice = prices[1]
	}
	salePrice = round2(salePrice)
	if salePrice > 0 {
		cache[templateID] = salePriceEntry{price: salePrice, cachedAt: time.Now()}
	}
	return salePrice, nil
}

func (m *Manager) adjustSalePrice(cfg config.UUAutoSellConfig, salePrice, buyPrice float64) float64 {
	if cfg.TakeProfit && buyPrice > 0 {
		salePrice = math.Max(salePrice, round2(buyPrice*(1+cfg.TakeProfitRatio)))
	}
	if cfg.UsePriceAdjustment && salePrice > cfg.PriceAdjustmentThreshold {
		salePrice = round2(math.Max(cfg.PriceAdjustmentThreshold, salePrice-0.01))
	}
	return salePrice
}

func (m *Manager) doAutoSell(ctx context.Context, cfg config.UUAutoSellConfig, priceCache map[int64]salePriceEntry, buyPriceCache map[int64]float64) error {
	opID := m.log.Begin("UUAutoSell", "执行悠悠有品自动上架出售检查")
	m.uu.SendDeviceInfoCtx(ctx)
	inv, err := m.uu.GetInventory(true)
	if err != nil {
		m.updateState("uu_auto_sell", true, err.Error())
		m.log.End(opID, logger.LevelError, "获取库存失败: %v", err)
		return err
	}
	var toSell []map[string]any
	for _, item := range inv {
		if ctx.Err() != nil {
			m.log.End(opID, logger.LevelWarn, "任务已取消")
			return ctx.Err()
		}
		if item["AssetInfo"] == nil {
			continue
		}
		tradable, _ := item["Tradable"].(bool)
		if !tradable || int(toFloat(item["AssetStatus"])) != 0 {
			continue
		}
		tpl, _ := item["TemplateInfo"].(map[string]any)
		if tpl == nil {
			continue
		}
		tplID := int64(toFloat(tpl["Id"]))
		name := fmt.Sprint(tpl["CommodityName"])
		buyStr := strings.ReplaceAll(fmt.Sprint(item["AssetBuyPrice"]), "购￥", "")
		buyPrice, _ := strconv.ParseFloat(strings.TrimSpace(buyStr), 64)
		buyPriceCache[tplID] = buyPrice

		if !containsAny(cfg.Names, name) || containsAny(cfg.BlacklistWords, name) {
			continue
		}
		if !sleepCtx(ctx, 5*time.Second) {
			m.log.End(opID, logger.LevelWarn, "任务已取消")
			return ctx.Err()
		}
		price, err := m.calcMarketSalePrice(priceCache, tplID)
		if err != nil || price == 0 {
			continue
		}
		price = m.adjustSalePrice(cfg, price, buyPrice)
		if cfg.MaxOnSalePrice > 0 && price > cfg.MaxOnSalePrice {
			continue
		}
		assetID := int64(toFloat(item["SteamAssetId"]))
		if assetID == 0 {
			continue
		}
		toSell = append(toSell, map[string]any{
			"AssetId":    assetID,
			"IsCanLease": false,
			"IsCanSold":  true,
			"Price":      price,
			"Remark":     "",
		})
	}
	if len(toSell) > 0 {
		okCount, err := m.uu.SellItems(toSell)
		if err != nil {
			m.updateState("uu_auto_sell", true, err.Error())
			m.log.End(opID, logger.LevelError, "上架出售失败: %v", err)
			return err
		}
		m.log.End(opID, logger.LevelInfo, "成功上架出售 %d 件物品", okCount)
	} else {
		m.log.End(opID, logger.LevelInfo, "库存 %d 件，暂无符合条件的出售物品", len(inv))
	}
	m.updateState("uu_auto_sell", true, "")
	return nil
}

func (m *Manager) doAutoSellChangePrice(ctx context.Context, cfg config.UUAutoSellConfig, priceCache map[int64]salePriceEntry, buyPriceCache map[int64]float64) error {
	opID := m.log.Begin("UUAutoSell", "执行悠悠在售物品自动改价")
	m.uu.SendDeviceInfoCtx(ctx)
	sellList, err := m.uu.GetSellList()
	if err != nil {
		m.updateState("uu_auto_sell", true, err.Error())
		m.log.End(opID, logger.LevelError, "获取在售列表失败: %v", err)
		return err
	}
	var updates []map[string]any
	for _, item := range sellList {
		if ctx.Err() != nil {
			m.log.End(opID, logger.LevelWarn, "任务已取消")
			return ctx.Err()
		}
		name := fmt.Sprint(item["name"])
		if !containsAny(cfg.Names, name) || containsAny(cfg.BlacklistWords, name) {
			continue
		}
		tplID := int64(toFloat(item["templateId"]))
		price, err := m.calcMarketSalePrice(priceCache, tplID)
		if err != nil || price == 0 {
			continue
		}
		price = m.adjustSalePrice(cfg, price, buyPriceCache[tplID])
		updates = append(updates, map[string]any{
			"CommodityId": int64(toFloat(item["id"])),
			"IsCanLease":  false,
			"IsCanSold":   true,
			"Price":       price,
			"Remark":      "",
		})
	}
	if len(updates) > 0 {
		okCount, err := m.uu.ChangeSalePrice(updates)
		if err != nil {
			m.updateState("uu_auto_sell", true, err.Error())
			m.log.End(opID, logger.LevelError, "在售改价失败: %v", err)
			return err
		}
		m.log.End(opID, logger.LevelInfo, "成功更新 %d/%d 件在售物品价格", okCount, len(updates))
	} else {
		m.log.End(opID, logger.LevelInfo, "在售 %d 件，无需改价", len(sellList))
	}
	m.updateState("uu_auto_sell", true, "")
	return nil
}

func containsAny(list []string, s string) bool {
	for _, k := range list {
		k = strings.TrimSpace(k)
		if k != "" && strings.Contains(s, k) {
			return true
		}
	}
	return false
}
