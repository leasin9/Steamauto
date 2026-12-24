package worker

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Steamauto/Steamauto-go/internal/config"
	"github.com/Steamauto/Steamauto-go/internal/logger"
	"github.com/Steamauto/Steamauto-go/internal/uu"
)

type leasePriceEntry struct {
	name       string
	shortPrice float64
	longPrice  float64
	deposit    float64
	cachedAt   time.Time
}

func (m *Manager) runUUAutoLease(ctx context.Context) {
	cfg := m.cfgStore.Get().UUAutoLease
	m.log.Info("UUAutoLease", "悠悠有品自动上架出租任务已启动 (每日 %s 上架 / 每 %d 分钟改价 / 每日 %s 设置0CD)", cfg.RunTime, cfg.Interval, cfg.ZeroCDRunTime)

	cache := make(map[int64]leasePriceEntry)

	// Run once on startup (with short delay)
	if !sleepCtx(ctx, 10*time.Second) {
		return
	}
	if err := m.doAutoLease(ctx, cfg, cache); errors.Is(err, uu.ErrLoginExpired) {
		return
	}
	_ = m.doAutoZeroCD(cfg)

	lastLeaseDate := ""
	lastZeroCDDate := ""
	nextPriceChange := time.Now().Add(time.Duration(cfg.Interval) * time.Minute)

	for {
		if !sleepCtx(ctx, 15*time.Second) {
			return
		}
		now := time.Now()
		today := now.Format("2006-01-02")
		hhmm := now.Format("15:04")

		if hhmm == cfg.RunTime && lastLeaseDate != today {
			lastLeaseDate = today
			if err := m.doAutoLease(ctx, cfg, cache); errors.Is(err, uu.ErrLoginExpired) {
				return
			}
		}
		if hhmm == cfg.ZeroCDRunTime && lastZeroCDDate != today {
			lastZeroCDDate = today
			_ = m.doAutoZeroCD(cfg)
		}
		if now.After(nextPriceChange) {
			nextPriceChange = now.Add(time.Duration(cfg.Interval) * time.Minute)
			if err := m.doAutoLeaseChangePrice(ctx, cfg, cache); errors.Is(err, uu.ErrLoginExpired) {
				return
			}
		}
	}
}

func (m *Manager) calcLeasePrice(cfg config.UUAutoLeaseConfig, cache map[int64]leasePriceEntry, templateID int64, minPrice, maxPrice float64) (shortP, longP, deposit float64, err error) {
	if entry, ok := cache[templateID]; ok && time.Since(entry.cachedAt) <= 20*time.Minute {
		return entry.shortPrice, entry.longPrice, entry.deposit, nil
	}
	list, err := m.uu.GetMarketLeasePrice(templateID, minPrice, maxPrice, 15)
	if err != nil {
		return 0, 0, 0, err
	}
	if len(list) == 0 {
		return 0, 0, 0, nil
	}
	var shortList, longList, depList []float64
	for i, it := range list {
		if it.LeaseUnitPrice > 0 && i < 10 {
			shortList = append(shortList, it.LeaseUnitPrice)
			if it.LeaseDeposit > 0 {
				depList = append(depList, it.LeaseDeposit)
			}
		}
		if it.LongLeaseUnitPrice > 0 {
			longList = append(longList, it.LongLeaseUnitPrice)
		}
	}
	if len(shortList) > 0 {
		shortP = math.Max(mean(shortList)*0.97, math.Max(shortList[0], 0.01))
	}
	if len(longList) == 0 {
		if shortP > 0 {
			longP = math.Max(shortP-0.01, 0.01)
		}
	} else {
		longP = math.Min(shortP*0.98, mean(longList)*0.95)
		longP = math.Max(longP, math.Max(longList[0], 0.01))
	}
	if len(depList) > 0 {
		minDep := depList[0]
		for _, d := range depList[1:] {
			if d < minDep {
				minDep = d
			}
		}
		deposit = math.Max(mean(depList)*0.98, minDep)
	}
	shortP = round2(shortP)
	longP = math.Min(round2(longP), shortP)
	deposit = round2(deposit)

	if cfg.EnableFixLeaseRatio && minPrice > 0 {
		shortP = math.Max(shortP, round2(minPrice*cfg.FixLeaseRatio))
		longP = math.Max(longP, round2(shortP*0.98))
	}
	if shortP > 0 {
		cache[templateID] = leasePriceEntry{
			name:       list[0].CommodityName,
			shortPrice: shortP,
			longPrice:  longP,
			deposit:    deposit,
			cachedAt:   time.Now(),
		}
	}
	return shortP, longP, deposit, nil
}

func (m *Manager) doAutoLease(ctx context.Context, cfg config.UUAutoLeaseConfig, cache map[int64]leasePriceEntry) error {
	opID := m.log.Begin("UUAutoLease", "执行悠悠有品自动上架出租检查")
	m.uu.SendDeviceInfoCtx(ctx)
	inv, err := m.uu.GetInventory(true)
	if err != nil {
		m.updateState("uu_auto_lease", true, err.Error())
		m.log.End(opID, logger.LevelError, "获取库存失败: %v", err)
		return err
	}
	var toLease []uu.OnLeaseShelfItem
	for _, item := range inv {
		if ctx.Err() != nil {
			m.log.End(opID, logger.LevelWarn, "任务已取消")
			return ctx.Err()
		}
		if item["AssetInfo"] == nil {
			continue
		}
		tradable, _ := item["Tradable"].(bool)
		status := int(toFloat(item["AssetStatus"]))
		tpl, _ := item["TemplateInfo"].(map[string]any)
		if tpl == nil {
			continue
		}
		price := toFloat(tpl["MarkPrice"])
		shortName := fmt.Sprint(item["ShotName"])
		if !tradable || status != 0 || price < cfg.FilterPrice || matchAnySubseq(cfg.FilterName, shortName) {
			continue
		}
		if !sleepCtx(ctx, 5*time.Second) {
			m.log.End(opID, logger.LevelWarn, "任务已取消")
			return ctx.Err()
		}
		tplID := int64(toFloat(tpl["Id"]))
		shortP, longP, dep, err := m.calcLeasePrice(cfg, cache, tplID, price, price*2)
		if err != nil || shortP == 0 {
			continue
		}
		assetID := int64(toFloat(item["SteamAssetId"]))
		if assetID == 0 {
			continue
		}
		shelfItem := uu.OnLeaseShelfItem{
			AssetID:          assetID,
			IsCanLease:       true,
			IsCanSold:        false,
			LeaseMaxDays:     cfg.LeaseMaxDays,
			LeaseUnitPrice:   shortP,
			LeaseDeposit:     fmt.Sprintf("%.2f", dep),
			CompensationType: cfg.CompensationType,
		}
		if cfg.LeaseMaxDays > 8 {
			lp := longP
			shelfItem.LongLeaseUnitPrice = &lp
		}
		toLease = append(toLease, shelfItem)
	}
	if len(toLease) > 0 {
		okCount, err := m.uu.PutItemsOnLeaseShelf(toLease)
		if err != nil {
			m.updateState("uu_auto_lease", true, err.Error())
			m.log.End(opID, logger.LevelError, "上架出租失败: %v", err)
			return err
		}
		m.log.End(opID, logger.LevelInfo, "成功上架出租 %d/%d 件物品", okCount, len(toLease))
	} else {
		m.log.End(opID, logger.LevelInfo, "库存 %d 件，暂无符合条件的新增出租物品", len(inv))
	}
	m.updateState("uu_auto_lease", true, "")
	return nil
}

func (m *Manager) doAutoLeaseChangePrice(ctx context.Context, cfg config.UUAutoLeaseConfig, cache map[int64]leasePriceEntry) error {
	opID := m.log.Begin("UUAutoLease", "执行悠悠在租物品自动改价")
	m.uu.SendDeviceInfoCtx(ctx)
	leased, err := m.uu.GetLeasedInventory()
	if err != nil {
		m.updateState("uu_auto_lease", true, err.Error())
		m.log.End(opID, logger.LevelError, "获取在租物品失败: %v", err)
		return err
	}
	var updated []uu.LeaseAsset
	for _, item := range leased {
		if ctx.Err() != nil {
			m.log.End(opID, logger.LevelWarn, "任务已取消")
			return ctx.Err()
		}
		if matchAnySubseq(cfg.FilterName, item.ShortName) {
			continue
		}
		shortP, longP, dep, err := m.calcLeasePrice(cfg, cache, item.TemplateID, item.Price, item.Price*2)
		if err != nil || shortP == 0 {
			continue
		}
		item.LeaseUnitPrice = shortP
		item.LeaseDeposit = dep
		item.LeaseMaxDays = cfg.LeaseMaxDays
		if cfg.LeaseMaxDays <= 8 {
			item.LongLeaseUnitPrice = 0
		} else {
			item.LongLeaseUnitPrice = longP
		}
		updated = append(updated, item)
	}
	if len(updated) > 0 {
		okCount, err := m.uu.ChangeLeasedPrice(updated, cfg.CompensationType)
		if err != nil {
			m.updateState("uu_auto_lease", true, err.Error())
			m.log.End(opID, logger.LevelError, "在租改价失败: %v", err)
			return err
		}
		m.log.End(opID, logger.LevelInfo, "成功更新 %d/%d 件在租物品价格", okCount, len(updated))
	} else {
		m.log.End(opID, logger.LevelInfo, "在租 %d 件，无需改价", len(leased))
	}
	m.updateState("uu_auto_lease", true, "")
	return nil
}

func (m *Manager) doAutoZeroCD(cfg config.UUAutoLeaseConfig) error {
	opID := m.log.Begin("UUAutoLease", "检查可开启 0CD 的租赁订单")
	list, err := m.uu.GetZeroCDList()
	if err != nil {
		m.log.End(opID, logger.LevelWarn, "获取 0CD 列表失败: %v", err)
		return err
	}
	var ids []int64
	for _, order := range list {
		comm, _ := order["commodityInfo"].(map[string]any)
		name := fmt.Sprint(comm["name"])
		if matchAnySubseq(cfg.FilterName, name) {
			continue
		}
		id := int64(toFloat(order["orderId"]))
		if id > 0 {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		if err := m.uu.EnableZeroCD(ids); err != nil {
			m.log.End(opID, logger.LevelWarn, "开启 0CD 失败: %v", err)
			return err
		}
		m.log.End(opID, logger.LevelInfo, "已成功为 %d 件物品开启 0CD", len(ids))
	} else {
		m.log.End(opID, logger.LevelInfo, "暂无可开启 0CD 的订单")
	}
	return nil
}

func mean(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	var sum float64
	for _, v := range vals {
		sum += v
	}
	return sum / float64(len(vals))
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func isSubsequence(needle, haystack string) bool {
	nr := []rune(strings.ToLower(needle))
	hr := []rune(strings.ToLower(haystack))
	i := 0
	for _, c := range hr {
		if i < len(nr) && c == nr[i] {
			i++
		}
	}
	return i == len(nr)
}

func matchAnySubseq(filters []string, name string) bool {
	for _, f := range filters {
		f = strings.TrimSpace(f)
		if f != "" && isSubsequence(f, name) {
			return true
		}
	}
	return false
}

func toFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	default:
		return 0
	}
}
