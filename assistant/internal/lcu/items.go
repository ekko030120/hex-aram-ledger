package lcu

import (
	"context"
	"sync"
)

// ItemPriceLookup maps Riot item IDs to full total gold cost (`priceTotal`) hydrated once from
// local read-only LCU `/lol-game-data/assets/v1/items.json`, correcting LiveClient's recipe-only
// `item.price` values while preserving 0g free items (e.g. 220013 Poro-Snax).
type ItemPriceLookup struct {
	mu     sync.RWMutex
	prices map[int]int
}

func NewItemPriceLookup() *ItemPriceLookup {
	return &ItemPriceLookup{prices: make(map[int]int)}
}

// HydrateFromLCU reads `/lol-game-data/assets/v1/items.json` once per LCU connection.
func (l *ItemPriceLookup) HydrateFromLCU(ctx context.Context, client *Client) int {
	if l == nil || client == nil {
		return 0
	}
	var list []struct {
		ID         int  `json:"id"`
		Price      int  `json:"price"`
		PriceTotal *int `json:"priceTotal"`
	}
	if err := client.GetJSON(ctx, "/lol-game-data/assets/v1/items.json", &list); err != nil {
		return 0
	}
	next := make(map[int]int, len(list))
	for _, it := range list {
		if it.ID <= 0 {
			continue
		}
		price := it.Price
		if it.PriceTotal != nil {
			price = *it.PriceTotal
		}
		if price < 0 {
			price = 0
		}
		next[it.ID] = price
	}
	if len(next) == 0 {
		return 0
	}
	l.mu.Lock()
	l.prices = next
	l.mu.Unlock()
	return len(next)
}

// Snapshot returns a read-safe copy of itemID -> priceTotal (nil if not yet hydrated).
func (l *ItemPriceLookup) Snapshot() map[int]int {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	if len(l.prices) == 0 {
		return nil
	}
	cp := make(map[int]int, len(l.prices))
	for k, v := range l.prices {
		cp[k] = v
	}
	return cp
}

// Set populates a single itemID -> priceTotal mapping (useful in unit tests).
func (l *ItemPriceLookup) Set(itemID, priceTotal int) {
	if l == nil || itemID <= 0 {
		return
	}
	if priceTotal < 0 {
		priceTotal = 0
	}
	l.mu.Lock()
	if l.prices == nil {
		l.prices = make(map[int]int)
	}
	l.prices[itemID] = priceTotal
	l.mu.Unlock()
}
