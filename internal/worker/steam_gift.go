package worker

import (
	"context"
	"fmt"
	"time"

	"github.com/Steamauto/Steamauto-go/internal/logger"
)

func (m *Manager) runSteamGiftAccept(ctx context.Context) {
	cfg := m.cfgStore.Get().SteamAutoAccept
	interval := time.Duration(cfg.Interval) * time.Second
	ignored := make(map[string]bool)

	for {
		opID := m.log.Begin("SteamGiftAccept", "检查 Steam 礼物报价 (间隔 %ds)", cfg.Interval)
		offers, err := m.steam.GetTradeOffers()
		if err != nil {
			m.updateState("steam_auto_accept", true, err.Error())
			m.log.End(opID, logger.LevelWarn, "获取待处理报价失败: %v", err)
		} else {
			m.updateState("steam_auto_accept", true, "")
			giftCount := 0
			acceptedCount := 0
			for _, offer := range offers {
				if ctx.Err() != nil {
					return
				}
				if ignored[offer.TradeOfferID] {
					continue
				}
				if len(offer.ItemsToGive) == 0 && len(offer.ItemsToReceive) > 0 {
					giftCount++
					if err := m.steam.AcceptTradeOffer(offer.TradeOfferID); err != nil {
						m.log.Warn("SteamGiftAccept", "接受礼物报价 %s 失败: %v", offer.TradeOfferID, err)
					} else {
						ignored[offer.TradeOfferID] = true
						acceptedCount++
						st := m.steam.Status()
						m.notifier.Send("自动接受礼物报价成功", fmt.Sprintf("报价号：%s\n收到物品数：%d", offer.TradeOfferID, len(offer.ItemsToReceive)), st.Username, st.SteamID)
					}
				}
			}
			m.log.End(opID, logger.LevelInfo, "待处理 %d 条 · 礼物 %d 条 · 已接受 %d 条", len(offers), giftCount, acceptedCount)
		}

		if !sleepCtx(ctx, interval) {
			return
		}
	}
}
