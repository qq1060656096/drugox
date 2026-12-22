package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
)

// pointsPerLoan 是还一本书加的积分。
const pointsPerLoan = 10

var (
	// ErrInvalid 表示请求缺少借阅号或读者。
	ErrInvalid = errors.New("loan_id and reader are required")
	// ErrReaderNotFound 表示读者没有登记。
	ErrReaderNotFound = errors.New("reader not found")
)

// AddPointsRequest 是 AddPoints 的请求：读者 Reader 还了借阅 LoanID 的书。
type AddPointsRequest struct {
	LoanID string `json:"loan_id"`
	Reader string `json:"reader"`
}

// Reader 是一位读者和他的积分。
type Reader struct {
	Reader string `json:"reader"`
	Points int    `json:"points"`
}

// ListReaderReply 是 ListReader 的返回，按读者排序。
type ListReaderReply struct {
	Items []Reader `json:"items"`
}

// PointService 是积分服务，可以并发使用。
type PointService struct {
	mu     sync.Mutex
	points map[string]int  // 读者 → 积分
	loans  map[string]bool // 已经加过分的借阅
}

// NewPointService 返回登记了读者 R-1、R-2 的 PointService。
func NewPointService() *PointService {
	return &PointService{points: map[string]int{"R-1": 0, "R-2": 0}, loans: map[string]bool{}}
}

// AddPoints 给还书的读者加分。同一个 LoanID 只加一次，再调也返回成功：消息会重复投递，调用方靠它去重。
// 缺字段时返回 ErrInvalid，读者没有登记时返回 ErrReaderNotFound。
func (s *PointService) AddPoints(_ context.Context, req *AddPointsRequest) error {
	if req.LoanID == "" || req.Reader == "" {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.points[req.Reader]; !ok {
		return fmt.Errorf("%w: %s", ErrReaderNotFound, req.Reader)
	}
	if !s.loans[req.LoanID] {
		s.loans[req.LoanID] = true
		s.points[req.Reader] += pointsPerLoan
	}
	return nil
}

// ListReader 列出所有读者和积分。
func (s *PointService) ListReader(context.Context) *ListReaderReply {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := make([]Reader, 0, len(s.points))
	for reader, points := range s.points {
		items = append(items, Reader{Reader: reader, Points: points})
	}
	slices.SortFunc(items, func(a, b Reader) int { return cmp.Compare(a.Reader, b.Reader) })
	return &ListReaderReply{Items: items}
}

// RegisterReader 登记读者，积分从 0 开始；已经登记的不变。
func (s *PointService) RegisterReader(_ context.Context, reader string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.points[reader]; !ok {
		s.points[reader] = 0
	}
}
