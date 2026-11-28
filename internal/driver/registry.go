package driver

import (
	"fmt"
	"sort"
	"sync"
)

// registry 是驱动注册表，按 ID 存取驱动实例。
type registry struct {
	mu      sync.RWMutex
	drivers map[string]Driver
}

var global = &registry{drivers: map[string]Driver{}}

// RegisterDriver 注册驱动；重复 ID 会覆盖旧注册。
func RegisterDriver(d Driver) {
	global.mu.Lock()
	defer global.mu.Unlock()
	global.drivers[d.ID()] = d
}

// GetDriver 按 ID 获取驱动。
func GetDriver(id string) (Driver, error) {
	global.mu.RLock()
	defer global.mu.RUnlock()
	d, ok := global.drivers[id]
	if !ok {
		return nil, fmt.Errorf("driver %q not registered", id)
	}
	return d, nil
}

// DriverIDs 返回已注册驱动 ID（排序后）。
func DriverIDs() []string {
	global.mu.RLock()
	defer global.mu.RUnlock()
	ids := make([]string, 0, len(global.drivers))
	for id := range global.drivers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
