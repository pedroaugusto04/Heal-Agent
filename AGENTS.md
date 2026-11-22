# AGENTS.md — heal-agent (Autonomous Repository Repair Service)

> **Verification Commands:** Before finalizing any change, run `go test -race ./...` and `go vet ./...`.

This document defines the non-negotiable rules for architecture, code style, security, performance, and testing for **heal-agent**. It must be strictly followed by developers and AI agents throughout all code generation and refactoring.

## 1. Core Philosophy: Radical Simplicity

* **Obvious code beats "clever" code:** Write direct, linear code that reads cleanly from top to bottom. Avoid language tricks, reflection (`reflect`), metaprogramming.
* **YAGNI (You Aren't Gonna Need It):** Do not add configurations, flags, hooks, or abstractions for hypothetical future scenarios. Solve the exact current requirement in the leanest way possible.
* **Zero dead code and zero obvious comments:** Do not leave commented-out functions, unused variables, or comments narrating the obvious (`// Increment counter`). Comments exist solely to explain the **"why"** behind a non-obvious technical decision (e.g., a specific SQLite `PRAGMA`, `bwrap` mount flag, or security boundary), never the **"what"**.

## 2. Prohibition of Paranoid Defensive Programming ("AI Slop")

AI models frequently pollute codebases with redundant checks for variables already guaranteed by the type system or internal flow. **This is strictly prohibited.**

* **Trust internal contracts:** If an internal function receives a struct or slice already validated at the boundary, **do not** add `if obj == nil`, `if len(str) == 0`, or repeated checks on every sub-function call.
* **Validate only at boundaries (Trust Boundaries):**
  * **External boundaries (validate strictly):** GitHub Webhook requests (HMAC-SHA256 signature, event headers, JSON payload), GitHub REST API responses, cloned repository archives (`tar.gz` extraction bounds and symlinks), Unix socket bridge requests, Agent CLI (`codex`/`agy`) structured JSON output, environment variables, and SQLite queries.
  * **Internal core (`domain/`, `worker/`):** Assume data is already sanitized. If an internal pointer must not be `nil`, do not write `if p == nil` to hide a bug — let it fail fast.
* **No silent fallbacks or `or` chains:** Never hide failures or missing data with arbitrary fallback chains (`a || b || c || "default"`). If mandatory data is missing, return an explicit error at the boundary or use a single deterministic default defined at initialization.

## 3. Linear Flow and Low Nesting (Flat Code)

* **"Happy Path" to the left:** Use *Early Returns* (guard clauses) to handle errors and exit cases at the very top of the function. The primary execution flow must never be indented inside `else` blocks.
* **Depth limit:** Avoid exceeding **2 levels of indentation** (`if` inside `for` inside `if`). If a 3rd level is needed, extract the inner block into a well-named private function.
* **No `else` after `return`:**
  ```go
  // BAD
  if err != nil {
      return err
  } else {
      process(data)
  }

  // GOOD
  if err != nil {
      return err
  }
  process(data)
  ```

## 4. Cohesion, File Size, and Modularity

* **Hard file size ceiling:** No `.go` file may exceed **400 lines** (with an absolute ceiling of **1,000 lines** only for purely declarative files such as SQL migrations). If a file exceeds 400 lines, it is accumulating responsibilities and must be split within the same package.
* **Small, focused functions:** A function must do **one single thing** and fit comfortably on a single screen (~30 to 50 lines).
* **Pragmatic reuse (DRY):** If business logic or data transformation appears in two places, extract it into a cohesive method within the corresponding domain. However, avoid coupling two things that only *look* similar but have distinct lifecycles.
* **No generic catch-all packages (`utils/`, `helpers/`, `common/`, `shared/`):** These directories become ownerless dumping grounds and create hidden coupling. Every helper function must live inside the package that consumes it (e.g., diff validation in `internal/agent/`, GitHub payload parsing in `internal/github/`).

## 5. SQLite, Sandbox Security, and Concurrency Invariants

* **Mandatory Rules for SQLite (`modernc.org/sqlite`):**
  * Configure `db.SetMaxOpenConns(1)` for the database pool. Set `_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)` in the DSN for every connection and configure `synchronous=NORMAL`.
  * Set `PRAGMA auto_vacuum = INCREMENTAL;` in `001_init.sql` before creating tables.
  * Multi-statement reservation checks (such as checking rolling hourly global/per-repo budgets and updating `started_at`) must run inside a single `db.BeginTx` transaction using only `tx` methods. Close rows promptly; never acquire another pool connection while holding the sole connection in a transaction or cursor.
* **Sandbox, Git Clone & Diff Security Invariants (`internal/github/` & `internal/agent/`):**
  * **Single-job host concurrency:** The host bridge (`heal-agent bridge`) enforces a 1-slot concurrency semaphore and verifies Unix socket ownership and permissions (`0700` parent directory, `0600` socket file).
  * **Credential-free `.git` workspace:** `heal-agent serve` performs a full `git clone` so the repair agent has full commit history (`git log`, `git blame`, `git diff`), but must remove remote URLs/credentials (`git remote remove origin`), `.git/hooks/`, `.env*`, `.codex/`, `.gemini/`, and `.agents/` before packaging the workspace for the bridge. The bridge never receives `GITHUB_TOKEN`.
  * **Unified `bwrap` isolation for both `codex` and `agy`:** Both CLIs must execute inside `bubblewrap` (`bwrap`) with `--die-with-parent`, `--new-session`, `--unshare-pid`, `--unshare-ipc`, `--unshare-uts`, `--clearenv`, and an isolated `tmpfs` `/home/heal` and `/tmp`. Host toolchains (`/usr`, `/bin`, `/lib`, `/lib64`, `/snap`, Node/NVM, Cargo/Rustup, Python/`uv`) are mounted strictly read-only (`--ro-bind-try`). Package caches use a dedicated host directory (`~/.cache/heal-agent`) rather than the host user's personal `$HOME`.
  * **Out-of-sandbox SHA-256 diff verification:** Never trust `git status` or agent claims to determine changed files. Snapshot all non-`.git` working tree files via SHA-256 before running the agent and compute diffs outside the sandbox afterward.
  * **Allowed vs. Blocked Paths:** Allow source/test files and dependency manifests up to `128 KiB` per file, and dependency lockfiles (`package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`, `go.sum`, `Cargo.lock`, `poetry.lock`, `composer.lock`) up to `4 MiB` per file (`6 MiB` total diff payload, max 24 files). Strictly block `.git/`, `.github/`, `Dockerfile*`, `compose*.yaml`, `docker-compose*.yml`, `deploy/`, `infra/`, `scripts/deploy/`, `.env*`, and build/vendor directories (`node_modules/`, `vendor/`, `dist/`, `build/`, `target/`).
* **Single, contextualized error handling:**
  * Never ignore errors with `_` without an explicit comment justifying why.
  * Never execute `slog.Error(...)` **and** `return err` together. Either handle and log the error at the top-level worker/HTTP boundary, or propagate it with context (`fmt.Errorf("clone repository %s: %w", repo, err)`).
* **Leak-free concurrency (Zero Goroutine Leaks):**
  * Every long-lived goroutine must accept `ctx context.Context`, respect `<-ctx.Done()`, and be awaited on shutdown via `sync.WaitGroup`.

## 6. Business Rule Testing & Protection Against Test Leakage

The goal of tests is to validate **business rules and observable behavior**, never to couple to internal implementation details. Production code must **never** be degraded or loosened to make testing easier.

* **100% Focus on Business Rules:**
  * Prioritize tests where product intelligence and security boundaries live: **GitHub Webhook HMAC & Filter validation**, **SQLite Queue deduplication & rolling hourly rate limits (`4/hr` global, `1/hr` per repo)**, **Full Git Clone credential/hook stripping**, **Archive extraction bounds & SHA-256 Diff allowlist/blocklist (including lockfile size limits)**, and **Worker Draft PR lifecycle & base-branch conflict detection**.
  * Do not write trivial tests for getters, setters, or empty structs.
* **Table-Driven Tests without Duplication:**
  * Use idiomatic Go *Table-Driven Tests* (`[]struct{ name string; input ...; want ... }`) with `t.Run(...)` to cover normal scenarios and edge cases without duplicating setup and assertions.
* **Forbidden Go Testing Anti-Patterns (Never Degrade Production Code):**
  1. **No optional (`nil`) dependencies:** Constructors (`NewWorker(...)`, `NewWebhookHandler(...)`) must require all mandatory dependencies explicitly. Never accept `nil` with `if dep == nil { dep = defaultDep }` just to omit arguments in tests.
  2. **Never export private symbols for tests:** Never change internal functions or fields from `lowercase` to `Uppercase` merely to access them from outside. Test through the package's public API or in-package `_test.go` files when testing package boundaries.
  3. **No global Monkey Patching (`var timeNow = time.Now`):** Never declare mutable global function variables to override in tests (this breaks `t.Parallel()` and introduces hidden global state). For time-dependent rules, pass `now time.Time` as an explicit parameter or inject a clock function via constructor where required by a background loop.
* **Prefer Lightweight Reals over Fragile Mocks:**
  * To test persistence and queries (`internal/storage`), use a real disk-backed SQLite database at `filepath.Join(t.TempDir(), "test.db")` running actual migrations and production WAL pragmas instead of `:memory:`.
  * To test Git clone packaging (`internal/github`), use a real local temporary Git repository created in `t.TempDir()` with real commits rather than mocking `git` commands.
  * Use simple test doubles (`httptest.NewServer` or 10-line fakes/stubs) only at external boundaries (`RepositoryAgent`, `Notifier`, GitHub HTTP API), asserting on the final produced outcome rather than counting internal method calls.

## 7. Quick Checklist Before Finalizing Any File

1. Is there any `if` checking a condition already guaranteed by the caller? *(If yes, remove it).*
2. Is there any `else` block that can be eliminated via an *early return*? *(If yes, refactor it).*
3. Was any dependency left optional (`nil`) or any private symbol exported solely for testing? *(If yes, fix it).*
4. Did the file exceed 400 lines or a function exceed 50 lines? *(If yes, split into cohesive units).*
5. Do the tests validate **business behavior** (inputs $\rightarrow$ outputs/effects) rather than internal implementation details? *(If no, rewrite them).*
