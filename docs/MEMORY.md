# Memory

All memory is local SQLite (`$APEX_DATA_DIR/apex.db`, file mode 0600, WAL). Nothing leaves the machine except the text sent to the configured model providers.

## What is stored

| Table | Content |
|---|---|
| `tasks`, `steps`, `observations`, `tool_executions` | Full task history: goal, plan, checkpoints, every tool call with arguments, output and duration, decisions and evidence. **Redacted before storage**: configured API keys and secret-shaped strings (`sk-…`, `gsk_…`, `AIza…`, Bearer tokens, `password=`/`token=`/`otp=`…). |
| `solutions` | Reusable results: request, normalized intent, key terms, code/answer, validation result, evidence, provider/model, **trust level**. |
| `knowledge`, `sources` | Research summaries with citations and retrieval timestamps. |
| `failures` | Classified failures (`provider_timeout`, `step_stalled`, `deadline_exceeded`, `precondition`, …) and the recovery taken. |
| `provider_health`, `metrics`, `audit`, `learning` | Provider history, latency samples, user actions, self-reported learning progress. |

Passwords, OTPs, cookies and session tokens are never written to memory. The browser refuses to fill credential fields and never observes their values.

## Trust levels

| Level | Meaning | Reused? |
|---|---|---|
| `unverified` | Produced but not executed/tested | Only shown as a reference, never reused as a trusted answer |
| `tested_locally` | Ran in the sandbox and passed its tests | Yes, after a requirement-difference check; exact matches are re-run before reuse |
| `verified_externally` | Confirmed by an external check | Yes |
| `rejected` | User or agent rejected it | Never |
| `superseded` | A newer verified solution exists for the same fingerprint | Never |

A solution can only be stored as `tested_locally` or `verified_externally` with evidence. Users can correct (`PATCH /api/v1/memory/solutions/{id}` with `notes`, `invalidated`, `reusable`) or delete solutions from the API and the dashboard.

## Retrieval

Hybrid scoring per candidate:

- **exact**: same normalized fingerprint;
- **FTS5 bm25** over the stored request and terms (Arabic-capable tokenizer);
- **keyword Jaccard** on normalized key terms;
- **embedding cosine** with local Ollama `embeddinggemma-2:270m` (`OLLAMA_EMBED_MODEL=none` disables this part).

Arabic and Egyptian requests are glossed to English through a normalization lexicon before matching, so `اعملي فانكشن تقلب السترنج` can match "reverse a string". Multi-word phrases are glossed first and consume their words; for example "القاسم المشترك الأكبر" becomes GCD, not "maximum".

## When reuse is blocked

A similar match is reused only if:
1. its trust level is trusted;
2. its score is ≥ the reuse threshold (0.5, tuned on the dev set);
3. the **difference checker** finds no requirement conflict.

The difference checker compares qualifier groups between the new request and the stored one, for example:
- sorted vs unsorted;
- ascending vs descending;
- recursive vs iterative;
- input/output and HTTP method;
- word vs line vs character;
- the shape of the output, bounds and partitioning (n groups vs chunks of size n);
- modulo, depth, copy depth;
- programming language.

A conflict blocks reuse, and the recorded reason names the difference. Every reuse decision (match type, score, differences, reusable or not) is recorded in the task checkpoint and shown in the dashboard's task insight.

## Measured quality

`docs/eval/MEMORY.md` reports the 200-query held-out test set (30 stored tasks × English/MSA/Egyptian/mixed phrasings, 36 near-misses, 14 unrelated). It was written after tuning on the 26-query dev set (`docs/eval/MEMORY-dev.md`).

| | P@1 | MRR | Wrong reuse | Missed reuse |
|---|---:|---:|---:|---:|
| Held-out run (primary) | 0.967 | 0.977 | 6 | 37 |
| After generic fixes (post-hoc, optimistic) | 0.980 | 0.990 | 0 | 42 |

The fixes made after the held-out run trade some correct reuses for safety: more missed reuse, no wrong reuse. An unbiased estimate needs a fresh held-out set (see STATUS).

Re-run:

```bash
go run ./cmd/apexeval memory-test   # needs Ollama with embeddinggemma-2:270m
```
