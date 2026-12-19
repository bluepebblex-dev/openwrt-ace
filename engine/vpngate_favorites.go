package main

// VPN Gate favorites are device-local and deliberately independent of the
// downloadable pool cache. A relay disappearing from vpngate.net must not
// delete a user's star, and refreshing the list must not rewrite its bytes.
// The cache and the favorites live in separate files for exactly that reason.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/bluepebblex-dev/openwrt-ace/engine/internal/filelock"
)

const (
	vpnGateFavoritesName = "vpngate-favorites.json"
	// A favorite is a tiny ID + timestamp, so a generous cap costs nothing
	// and never silently drops a star the user deliberately placed.
	vpnGateFavoritesMax = 5000
)

type vpnGateFavorite struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
}

type vpnGateFavoritesFile struct {
	Favorites []vpnGateFavorite `json:"favorites"`
}

var vpnGateFavoritesMu sync.Mutex

func vpnGateFavoritesPath() (string, error) {
	d, err := appDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, vpnGateFavoritesName), nil
}

func loadVPNGateFavoritesLocked() map[string]time.Time {
	out := map[string]time.Time{}
	p, err := vpnGateFavoritesPath()
	if err != nil {
		return out
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return out
	}
	var f vpnGateFavoritesFile
	if json.Unmarshal(raw, &f) != nil {
		return out
	}
	for _, item := range f.Favorites {
		if item.ID != "" {
			out[item.ID] = item.At
		}
	}
	return out
}

func saveVPNGateFavoritesLocked(m map[string]time.Time) error {
	p, err := vpnGateFavoritesPath()
	if err != nil {
		return err
	}
	items := make([]vpnGateFavorite, 0, len(m))
	for id, at := range m {
		items = append(items, vpnGateFavorite{ID: id, At: at})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	raw, err := json.MarshalIndent(vpnGateFavoritesFile{Favorites: items}, "", "  ")
	if err != nil {
		return err
	}
	return writeVPNGateFile(p, raw)
}

// vpnGateFavoriteIDs returns a stable list for the UI. A stale entry stays:
// the picker marks an absent relay as "已下线" rather than losing the star.
func vpnGateFavoriteIDs() []string {
	vpnGateFavoritesMu.Lock()
	m := loadVPNGateFavoritesLocked()
	vpnGateFavoritesMu.Unlock()
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// isVPNGateFavorite reports whether the id is already starred. A star belongs
// to the user, not to the current pool: the UI shows offline favorites so they
// must stay readable (and removable) after the relay vanishes from vpngate.net.
func isVPNGateFavorite(id string) bool {
	vpnGateFavoritesMu.Lock()
	defer vpnGateFavoritesMu.Unlock()
	_, ok := loadVPNGateFavoritesLocked()[id]
	return ok
}

// canToggleVPNGateFavorite is the bridge command's guard. Starring requires a
// live node; unstarring accepts an id we still hold from an earlier session.
func canToggleVPNGateFavorite(id string, nodes []vpnGateNode) bool {
	if id == "" {
		return false
	}
	for i := range nodes {
		if nodes[i].id() == id {
			return true
		}
	}
	return isVPNGateFavorite(id)
}

// toggleVPNGateFavorite flips one star and returns its new state.
// The caller must have validated the id with canToggleVPNGateFavorite.
func toggleVPNGateFavorite(id string) (bool, error) {
	if id == "" {
		return false, os.ErrInvalid
	}
	vpnGateFavoritesMu.Lock()
	defer vpnGateFavoritesMu.Unlock()
	p, err := vpnGateFavoritesPath()
	if err != nil {
		return false, err
	}
	m := loadVPNGateFavoritesLocked()
	starred := false
	if _, ok := m[id]; ok {
		delete(m, id)
	} else {
		if len(m) >= vpnGateFavoritesMax {
			return false, os.ErrInvalid
		}
		m[id] = time.Now().UTC()
		starred = true
	}
	err = filelock.WithLock(p, func() error { return saveVPNGateFavoritesLocked(m) })
	return starred, err

}
