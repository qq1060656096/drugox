// Package biz 是 article 模块的业务层：领域对象 Article、存取接口 ArticleRepo 和业务规则 ArticleUsecase。
//
// 它不依赖 HTTP、数据库和缓存：ArticleRepo 由 data 包实现，service 包把请求转成 Article 后调用 ArticleUsecase。
// 单元测试把 ArticleRepo 换成内存实现。
package biz

import (
	"cmp"
	"context"
	"errors"
	"time"
)

// 文章状态，写在 Article.Status 里。
const (
	// StatusDraft 是草稿，新建、修改文章没指定状态时用它。
	StatusDraft = "draft"
	// StatusPublished 是已发布。
	StatusPublished = "published"
)

// ErrNotFound 表示文章不存在，ArticleRepo 的实现找不到文章时返回它。
var ErrNotFound = errors.New("article: not found")

// Article 是文章。
type Article struct {
	// ID 是文章的唯一标识，新建时由 ArticleRepo 填上。
	ID uint64
	// Title 是标题。
	Title string
	// Body 是正文。
	Body string
	// Status 是状态：StatusDraft 或 StatusPublished。
	Status string
	// CreatedAt 是创建时间，新建时由 ArticleRepo 填上。
	CreatedAt time.Time
	// UpdatedAt 是最后修改时间，新建、修改时由 ArticleRepo 填上。
	UpdatedAt time.Time
}

// ArticleRepo 是 ArticleUsecase 需要的文章存取接口（接口定义在使用方），data 包实现它。
// 找不到文章时返回 ErrNotFound。
type ArticleRepo interface {
	// List 按 ID 倒序（新的在前）返回第 page 页（从 1 开始）的 size 篇文章，以及文章总数。
	List(ctx context.Context, page, size int) ([]Article, int64, error)
	// Get 返回 ID 为 id 的文章。
	Get(ctx context.Context, id uint64) (Article, error)
	// Create 保存新文章 a，并填上 a.ID、a.CreatedAt、a.UpdatedAt。
	Create(ctx context.Context, a *Article) error
	// Update 按 a.ID 替换文章的标题、正文和状态，并把 a 更新成修改后的整篇文章（包括 CreatedAt、UpdatedAt）。
	Update(ctx context.Context, a *Article) error
	// Delete 删除 ID 为 id 的文章。
	Delete(ctx context.Context, id uint64) error
}

// ArticleUsecase 是文章的业务规则：新建、修改文章没指定状态时是草稿。
type ArticleUsecase struct {
	repo ArticleRepo
}

// NewArticleUsecase 创建 ArticleUsecase。
func NewArticleUsecase(repo ArticleRepo) *ArticleUsecase {
	return &ArticleUsecase{repo: repo}
}

// List 返回第 page 页（从 1 开始）的 size 篇文章，以及文章总数。
func (uc *ArticleUsecase) List(ctx context.Context, page, size int) ([]Article, int64, error) {
	return uc.repo.List(ctx, page, size)
}

// Get 返回 ID 为 id 的文章，文章不存在时返回 ErrNotFound。
func (uc *ArticleUsecase) Get(ctx context.Context, id uint64) (Article, error) {
	return uc.repo.Get(ctx, id)
}

// Create 新建文章 a，没指定状态时是草稿；成功后 a 里是保存后的整篇文章。
func (uc *ArticleUsecase) Create(ctx context.Context, a *Article) error {
	a.Status = cmp.Or(a.Status, StatusDraft)
	return uc.repo.Create(ctx, a)
}

// Update 用 a 整体替换 ID 为 a.ID 的文章的标题、正文和状态，没指定状态时是草稿；
// 成功后 a 里是修改后的整篇文章。文章不存在时返回 ErrNotFound。
func (uc *ArticleUsecase) Update(ctx context.Context, a *Article) error {
	a.Status = cmp.Or(a.Status, StatusDraft)
	return uc.repo.Update(ctx, a)
}

// Delete 删除 ID 为 id 的文章，文章不存在时返回 ErrNotFound。
func (uc *ArticleUsecase) Delete(ctx context.Context, id uint64) error {
	return uc.repo.Delete(ctx, id)
}
