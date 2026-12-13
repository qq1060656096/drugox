# drugox-rag

[简体中文](README.md) | English

Search a local Markdown or plain-text collection. Ollama computes embeddings; PostgreSQL with pgvector stores the passages and vectors. Answers use retrieved passages and include verifiable sources. No Redis, queue, or cloud credentials are required.

## Start from scratch

If you have not generated a project yet, install the CLI with Go 1.27 or later, make sure Go's binary installation directory is on your `PATH`, then generate `mykb/`:

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
drugox new mykb --profile rag --mod-path example.com/mykb
cd mykb
```

Requires Go 1.27, Docker Compose and local Ollama. Run the application commands below **in the generated project root**. The app runs on the host. Compose exposes PostgreSQL only at `127.0.0.1:15432`; the example password is for local development only.

```bash
cp .env.example .env
make up
make migrate
```

Start local Ollama (default `127.0.0.1:11434`), then explicitly prepare both models. Downloads need network access and several GB of disk. Inference uses local memory and may be slower with limited GPU memory. The app, migrations and unit tests never pull models.

```bash
ollama pull bge-m3
ollama pull qwen2.5:3b
```

Alternatively, run Ollama in Compose. Do not run both services on port 11434:

```bash
docker compose --profile models up -d ollama
docker compose exec ollama ollama pull bge-m3
docker compose exec ollama ollama pull qwen2.5:3b
```

## Import, search and ask

```bash
printf '# Deployment manual\n\nThe default service port is 19081.\n' > deploy.md
go run ./cmd/app rag import --source deploy deploy.md
go run ./cmd/app serve
```

Query from another terminal. Use `search` to check retrieval independently: it does not call the generation model.

```bash
curl -sS -H 'Content-Type: application/json' -d '{"question":"What is the default service port in the deployment manual?"}' http://127.0.0.1:8080/rag/search
curl -sS -H 'Content-Type: application/json' -H 'Accept-Language: en' -d '{"question":"What is the default service port in the deployment manual?"}' http://127.0.0.1:8080/rag/ask
```

`search` returns `hits` by descending cosine similarity with `source`, `title`, `paragraph` (one-based body paragraph), `offset` (zero-based character offset in the paragraph), `text`, and `score`. `ask` returns `grounded`, `answer`, and `citations`. The server resolves references against the current hits rather than trusting model-provided paths. If nothing meets the threshold, `search` returns `{"hits":[]}` and `ask` skips generation, returning `{"grounded":false,"answer":"No supporting evidence found","citations":[]}` in English. Database and model failures are errors, not misses. Retrieval does not guarantee factual correctness: inspect the citations.

Reimporting the same `--source` replaces that entire document. If any embedding batch or database write fails, the old version remains. Different sources are independent. Change the port in `deploy.md` to `29082`, run the same import command, then search again: only the new port should appear. Input must be a UTF-8 `.md`/`.txt` file, at most 1 MiB and 512 chunks. Blank lines and Markdown ATX headings separate paragraphs; long paragraphs split every 800 characters. HTTP endpoints do not accept file paths.

## Configuration and tests

- `.env` controls `OLLAMA_URL`, `RAG_EMBED_MODEL`, `RAG_CHAT_MODEL`, `DB_DEFAULT_DSN`, and `HTTP_ADDR`. Defaults are for a host process. If containerizing the app, use container-network addresses (`postgres:5432` and `ollama:11434` in Compose) and set the in-container listener. A remote Ollama receives questions and evidence. The example has no authentication; do not expose it publicly.
- Vectors have 1024 dimensions; `bge-m3` is the default. Retrieval is scoped to the embedding model. Reimport each source after changing the model or replacing a model under the same name. Changing dimensions also requires a migration and a change to `biz.Dimensions`. Changing the chat model does not require reimporting.
- In `config/config.yaml`, `rag.top_k` defaults to 4 (1–8); `rag.min_score` defaults to 0.55 (cosine similarity, not probability). Calibrate it on relevant and unrelated questions about your data. A higher threshold returns fewer hits.
- `make test` needs no database or models. `make test-integration` uses real temporary PostgreSQL databases and a local HTTP model stub; the database account needs permission to create databases. For a real-model smoke test, run the command below. `make down` stops Compose services and preserves volumes. Stop the host app with Ctrl-C.

```bash
DRUGOX_TEST_POSTGRES_DSN='postgres://rag:rag_dev@127.0.0.1:15432/postgres?sslmode=disable' DRUGOX_TEST_OLLAMA_URL=http://127.0.0.1:11434 go test -tags ragmodel -run TestLocalModel -v -count=1 ./cmd/app
```

The knowledge module lives in `internal/module/rag`. `drugox module new` still copies `hello`, not the knowledge base or its migrations. See [AGENTS.md](AGENTS.md) for development conventions.
