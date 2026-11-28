package app

import (
	"github.com/pgpilot/pgpilot/internal/sqlhistory"
)

// HistoryService 执行历史服务（F-E09）。
type HistoryService struct {
	a *App
}

// NewHistoryService 创建服务。
func NewHistoryService(a *App) *HistoryService { return &HistoryService{a: a} }

// List 返回最近执行历史（倒序）。
func (s *HistoryService) List(limit int) ([]sqlhistory.Entry, error) {
	return s.a.History.List(limit)
}

// Clear 清空历史。
func (s *HistoryService) Clear() error { return s.a.History.Clear() }
