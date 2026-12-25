# 2. Existing callers: two versions of the API

[简体中文](02-versions.md) | English

**What happened**: the new app wants the description to be called `intro` and a boolean `on_sale` for whether the product is for sale. But the old app still uses the old format, so it cannot change.

**What to do**: add a v2. Both versions share the same business rules and only return different formats, so only the `service` and `entry` layers change.

Create `internal/module/product/service/product_v2.go`:

```go
package service

import (
	"context"

	"shop/internal/module/product/biz"
)

// ProductV2Output is a product as v2 returns it: the description is called intro, and on_sale says whether it is
// for sale.
type ProductV2Output struct {
	ID     uint64 `json:"id"`
	Name   string `json:"name"`
	Intro  string `json:"intro"`
	OnSale bool   `json:"on_sale"`
}

// GetProductV2 returns the product with the given ID. It uses the same usecase as v1 and only returns another format.
func (s *ProductService) GetProductV2(ctx context.Context, id uint64) (*ProductV2Output, error) {
	p, err := s.uc.GetProduct(ctx, id)
	if err != nil {
		return nil, err
	}
	return &ProductV2Output{ID: p.ID, Name: p.Name, Intro: p.Description, OnSale: p.Status == biz.StatusActive}, nil
}
```

Replace `Routes` in `internal/module/product/entry/http.go` with:

```go
// Routes registers the endpoints of this module on r.
func (h *HTTP) Routes(r chi.Router) {
	for _, v1 := range []string{"", "/v1"} { // the old address without a version is v1 too
		r.Get(v1+"/products", mhttpx.Handle(h.list))
		r.Post(v1+"/products", mhttpx.Handle(h.create))
		r.Get(v1+"/products/{id}", mhttpx.Handle(h.get))
		r.Put(v1+"/products/{id}", mhttpx.Handle(h.update))
		r.Delete(v1+"/products/{id}", mhttpx.Handle(h.delete))
	}
	r.Get("/v2/products/{id}", mhttpx.Handle(h.getV2))
}

// getV2 handles GET /v2/products/{id}.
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

Restart the service. Both versions work at the same time:

```bash
curl -s localhost:8080/v1/products/1
# {"id":1,"name":"Keyboard","description":"Mechanical, 87 keys","status":"active",...}
curl -s localhost:8080/v2/products/1
# {"id":1,"name":"Keyboard","intro":"Mechanical, 87 keys","on_sale":true}
```

Next: [3. More visitors: add a cache](03-cache.en.md)
