# 1. The shop opens: one project, one module

[简体中文](01-small.md) | English

**What happened**: a small shop is about to open, and first it needs a place to manage its products.

Install the CLI, generate the project, generate the product module, and start it:

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@0.4.x
drugox new shop
cd shop
drugox module new product
make init
go run ./cmd/app serve
```

`drugox new` generates an empty project, and `module new` generates a module: a table with create, read, update and delete, validation, pagination, translations and tests.

In another terminal, in `shop/`, add a product and look it up:

```bash
curl -s -H 'Content-Type: application/json' -d '{"name":"Keyboard","description":"Mechanical, 87 keys"}' localhost:8080/products
curl -s localhost:8080/products/1
# {"id":1,"name":"Keyboard","description":"Mechanical, 87 keys","status":"active",...}
```

You have create, read, update and delete without writing a line. A mistake in the request returns a translated message:

```bash
curl -s -H 'Accept-Language: en' -H 'Content-Type: application/json' -d '{"description":"no name"}' localhost:8080/products
# {"type":"about:blank","title":"Unprocessable Entity","status":422,...,"errors":[{"field":"name","rule":"required","message":"name is required"}],...}
```

The project now has one module, `product`, and one process, and its data is in the SQLite file `runtime/app.db`. The generated module has three fields, name, description and status: a `status` of `active` means the product is for sale, `inactive` that it has been taken off the shelf.

Whenever you have changed the code below, press Ctrl+C in the first terminal and run `go run ./cmd/app serve` again. To have it restart by itself, use `make run`.

Next: [2. Existing callers: two versions of the API](02-versions.en.md)
