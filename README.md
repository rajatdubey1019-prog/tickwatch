# tickwatch

A real-time market alert engine in Go on the Twelve Data feed. Traders describe events as rules; the engine checks stream rules on every live tick and daily rules on daily candles and fundamentals, and stores each firing as exactly one alert.

- **API:** https://engine-production-43128018.up.railway.app (machine-readable description at [`/openapi.json`](https://engine-production-43128018.up.railway.app/openapi.json))
- **UI:** https://tickwatch-six.vercel.app
- **Demo and operations runbook:** [`DEMO.md`](DEMO.md)

## Run it

```bash
# needs Go 1.27+
export TWELVEDATA_API_KEY=...      # or put API_KEY=... in .env
go run . serve                     # listens on :8080, stores state in data/tickwatch.db
go test ./...                      # unit tests (the Docker build runs them with -race)
go run . check-indicators --symbol BTC/USD --interval 1min   # engine indicators vs the API
```

| Variable | Default | Meaning |
| --- | --- | --- |
| `TWELVEDATA_API_KEY` | (required) | Twelve Data key, REST and WebSocket |
| `PORT` | `8080` | HTTP port |
| `DB_PATH` | `data/tickwatch.db` | SQLite file; put it on a persistent volume |
| `CREDITS_PER_MINUTE` | `600` | REST credit budget (the key allows 610) |
| `LOG_LEVEL` | `INFO` | `DEBUG` logs every tick with its feed lag |

Deployment: the `Dockerfile` runs `go vet` and `go test -race` in the build stage, then ships a static binary. `scripts/run.sh` is the container entrypoint and restarts the engine immediately if it dies, so `kill -9 $(pidof tickwatch)` inside the container is a clean restart test. On Railway the database lives on a volume mounted at `/data`. The UI in `web/` is one static page (Vercel).

## Levels

| Level | Status | Notes |
| --- | --- | --- |
| 1. Daily data | Done | Price, any API indicator on `1day`, `all`/`any` to any depth, backtest. Daily rules also fire live: a worker checks them every minute and fires on closed candles it has not seen yet. |
| 2. Stream | Done | WebSocket prices, price rules, one alert per crossing, public URL. |
| 3. Restart | Done | Rules, rule state and alerts are in SQLite; `kill -9` loses nothing that was acknowledged. The stream reconnects within about a second and resubscribes. |
| 4. Indicators on the stream | Done | Candles built from ticks, `sma`, `ema`, `rsi`, `macd`, `bbands`, `roc` computed incrementally, warmed up with 500 candles from `/time_series`. `check-indicators` shows a worst difference of 0.0004% against the API on the same candles. |
| 5. Stream at scale | Done | A tick only touches its own symbol's rules; per-symbol state is bounded; engine latency from receiving a tick to the saved alert is milliseconds (see Latency). |
| 6. Fundamentals | Done | `field` reads any endpoint and path, including array indexes; missing paths are false. |
| 7. Thousands of instruments | Done, not load-tested at that size | One shared credit limiter, `429` waits for the next minute, identical calls shared. Daily answers stay cached until the next daily close (midnight UTC for crypto and forex, 16:00 New York for stocks), so a symbol costs about one call per day plus a short refresh window after the close. Fundamentals refresh every 6 h. |
| 8. News and earnings | Partly | Earnings work through `field` (`earnings.earnings.0.surprise_prc`), and the UI has an earnings filter (report and metric pickers) that fires live on daily rules. No news rules: this key has no news endpoint. |
| 9. UI | Done | One-screen trader console: an alert assistant that takes plain words, quick presets (Breakout, Oversold, Trend cross, Daily dip), a builder where each side is Price, RSI, SMA, EMA, MACD, Bollinger, Change %, Number or Earnings, with AND conditions in OR groups; Fired and Watching panels, a backtest per rule (daily or intraday), browser notifications; tab bar on phones. |

Beyond the levels: **intraday backtests** for stream rules. `GET .../backtest?interval=5min&bars=500` replays the last N closed bars of a stream interval through the same candle series, indicators and condition evaluation as the live engine, one evaluation per bar close. Each indicator interval is fed from its own bars, so a 15min RSI rule replayed on 5min bars sees 15min candles exactly when they close. `interval=1day` (the default) is the daily backtest above, unchanged.

## How it works

```
                 WebSocket ticks                         POST /eval/ticks
                        |                                       |
          marketdata/worker (reconnect, resubscribe)            |
                        |                                       |
                        v                                       v
             stream/service.Engine.Submit ----> same apply() path <---- Engine.Ingest
                        |  shard by hash(symbol): ordered per symbol
                        v
   symbol state: last tick, candles per interval, indicators, per-rule state
                        |  index[symbol] -> only this symbol's rules
                        v
          condition.Evaluate (operand + operator registries)
                        |  fired?
                        v
     one SQLite transaction: alert rows + the rule state that says it fired
```

Code layout follows `app/<domain>/{controller,service,repository,worker}`:

| Domain | What it does |
| --- | --- |
| `app/condition` | Parses and validates rule JSON into a tree, evaluates it. Operands (`value`, `price`, `indicator`, `field`) and operators (`gt`, `gte`, `lt`, `lte`, `crosses_above`, `crosses_below`) are one registry entry each. |
| `app/indicator` | Candle builder and incremental indicators; each indicator is one registry entry (parameters, outputs, constructor). |
| `app/rules` | Rules API, validation, storage; notifies the engines when rules come and go. |
| `app/stream` | The stream engine, its persisted state and `POST /eval/ticks`. |
| `app/daily` | Backtests and the live daily worker. |
| `app/alerts` | Alerts API and storage. |
| `app/marketdata` | Twelve Data REST client (credits, cache, 429) and the WebSocket feed. |
| `app/platform` | Config, SQLite, HTTP server, errors, ids. |

### How rules are found for a tick

The engine keeps `index: symbol -> []rule`, rebuilt copy-on-write when a rule is added or deleted, so a tick reads it under a read lock without allocating. A tick for `EUR/USD` evaluates only the rules that list `EUR/USD`; thousands of rules on other symbols cost nothing. Live ticks are sharded by `hash(symbol)` over a fixed set of goroutines, so each symbol's ticks stay in order while different symbols run in parallel. Each symbol has its own lock; `POST /eval/ticks` takes the locks of the symbols in the request (sorted, so no deadlock) and runs the same `apply` function as live ticks.

Indicators are shared: all rules on `rsi(5min, 14)` for one symbol read one incrementally updated value on the last closed candle. A candle closes when the first tick of the next interval arrives.

### How duplicate alerts are prevented

A rule fires when its condition goes from false to true. The per rule and symbol state (`active` plus the previous left and right values for crossings) is saved in the **same SQLite transaction** as the alert it produces. So after `kill -9` either both the alert and the "already fired" state are on disk, or neither is and the tick was never acknowledged. On start the engine reloads that state before it accepts ticks, so an always-true rule never fires a second time. Crossings need a previous value: the first tick after a rule is created, or after a gap with no value, is never a crossing. State of every touched symbol is also flushed every 2 s, and for `EVAL:` symbols at the end of every request, including their candles, so crossings and indicators continue across a restart.

Daily rules work the same way with their own state (last evaluated candle date plus the condition state), saved together with their alerts.

### How credits are spent

All REST calls go through one limiter (600 per wall-clock minute, the key allows 610). A `429` marks the minute as spent and the call waits for the next minute instead of retrying. Identical calls in flight are shared, and answers are cached by how fresh they must be:

| Call | Credits | Cache |
| --- | --- | --- |
| Daily candles (`time_series 1day`) | 1 per symbol | until the next daily close; every 5 min in the 3 h after a close |
| Daily indicator (`/rsi`, `/sma`, any) | 1 per symbol and parameter set | same as daily candles |
| Fundamentals (`/earnings`, `/statistics`, ...) | 1 per symbol and endpoint | 6 h (fresher than one day) |
| Stream warm-up (`time_series` 500 candles) | 1 per symbol and interval, once | not cached |
| Live prices | WebSocket, no REST credits | |

A backtest over 30 days for one symbol with one indicator costs 2 credits, and the live daily worker reuses the same cached answers. An intraday backtest costs 1 credit per symbol for the replayed bars plus 1 per other indicator interval.

## Latency

The feed's tick timestamps are rounded down to the minute (every tick in a minute carries `hh:mm:00`), so `detected_at - triggered_at` is between 0 and 60 s for any engine on this feed. To show the engine's own speed, every alert also carries `received_at`, when the engine received the tick. `detected_at - received_at` is the engine latency and is a few milliseconds.

## Load

Local run of `POST /eval/ticks` with 3,000 rules from 300 users on 300 symbols (price crossings, RSI and SMA rules): 60,000 ticks in 3.6 s, about 16,800 ticks/s, 59 ms median per 1,000-tick request including the SQLite commit, 79 MB resident memory. Candle history is capped at 600 per symbol and interval, so memory grows with symbols and rules, not with time.

## API

| Request | Response |
| --- | --- |
| `POST /users/{user_id}/rules` | `201` with the rule (`rule_id`, `kind`), or `400 {"error": "<JSON path>: <what to fix>"}` |
| `GET /users/{user_id}/rules` | `{"rules": [...]}` |
| `GET /users/{user_id}/rules/{rule_id}` | the rule |
| `DELETE /users/{user_id}/rules/{rule_id}` | `{"deleted": "<rule_id>"}` |
| `GET /users/{user_id}/alerts?since=` | `{"alerts": [...]}` oldest first, `detected_at >= since` |
| `GET /users/{user_id}/rules/{rule_id}/backtest?days=30` | `{"alerts": [{"symbol", "triggered_at": "YYYY-MM-DD", "values"}]}` |
| `GET /users/{user_id}/rules/{rule_id}/backtest?interval=5min&bars=500` | stream rules: `{"alerts": [{"symbol", "triggered_at": "<bar start, RFC 3339>", "values"}], "interval", "bars"}` |
| `POST /eval/ticks` | `{"accepted": N}` after every tick is checked and saved; all or nothing |
| `POST /users/{user_id}/assistant` with `{"text": "alert me when BTC crosses 100k"}` | `201 {"reply", "rule"}`: a deterministic parser (no language model) turns the words into a rule and creates it through the rules API; `400` says what is missing |

Example rule:

```json
{
  "name": "EUR/USD above 1.085 with low RSI",
  "symbols": ["EUR/USD"],
  "condition": {"all": [
    {"left": {"price": {}}, "op": "crosses_above", "right": {"value": 1.085}},
    {"left": {"indicator": {"name": "rsi", "interval": "5min", "time_period": 14}}, "op": "lt", "right": {"value": 40}}
  ]}
}
```

Indicators on `1min`, `5min`, `15min`, `30min` or `1h` run on the stream; `1day` and `field` make a daily rule. Multi-output indicators take an `output` key (`macd_signal`, `upper_band`, ...). Mixing stream and daily operands in one rule is a `400` that says to split it.
