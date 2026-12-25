# 2. 有了老用户：新旧接口并存

简体中文 | [English](02-versions.en.md)

**遇到了什么**：新版 App 想把介绍叫 `intro`，在不在卖用一个布尔值 `on_sale`；可是老版 App 还在用原来的格式，不能改。

**怎么做**：加一个 v2。两版用同一份业务规则，只是返回的格式不同，所以只动 `service` 和 `entry` 两层。

新建 `internal/module/product/service/product_v2.go`：

```go
package service

import (
	"context"

	"shop/internal/module/product/biz"
)

// ProductV2Output 是 v2 返回的商品：介绍叫 intro，在不在卖用布尔值 on_sale。
type ProductV2Output struct {
	ID     uint64 `json:"id"`
	Name   string `json:"name"`
	Intro  string `json:"intro"`
	OnSale bool   `json:"on_sale"`
}

// GetProductV2 返回 ID 为 id 的商品，和 v1 用同一个 usecase，只是返回的格式不同。
func (s *ProductService) GetProductV2(ctx context.Context, id uint64) (*ProductV2Output, error) {
	p, err := s.uc.GetProduct(ctx, id)
	if err != nil {
		return nil, err
	}
	return &ProductV2Output{ID: p.ID, Name: p.Name, Intro: p.Description, OnSale: p.Status == biz.StatusActive}, nil
}
```

把 `internal/module/product/entry/http.go` 里的 `Routes` 换成：

```go
// Routes 在 r 上注册本模块的接口。
func (h *HTTP) Routes(r chi.Router) {
	for _, v1 := range []string{"", "/v1"} { // 没有版本号的老地址也是 v1
		r.Get(v1+"/products", mhttpx.Handle(h.list))
		r.Post(v1+"/products", mhttpx.Handle(h.create))
		r.Get(v1+"/products/{id}", mhttpx.Handle(h.get))
		r.Put(v1+"/products/{id}", mhttpx.Handle(h.update))
		r.Delete(v1+"/products/{id}", mhttpx.Handle(h.delete))
	}
	r.Get("/v2/products/{id}", mhttpx.Handle(h.getV2))
}

// getV2 处理 GET /v2/products/{id}。
func (h *HTTP) getV2(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	out, err := h.svc.GetProductV2(r.Context(), id)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}
```

重启服务，两版同时可用：

```bash
curl -s localhost:8080/v1/products/1
# {"id":1,"name":"Keyboard","description":"Mechanical, 87 keys","status":"active",...}
curl -s localhost:8080/v2/products/1
# {"id":1,"name":"Keyboard","intro":"Mechanical, 87 keys","on_sale":true}
```

下一步：[3. 逛的人多了：加缓存](03-cache.md)
