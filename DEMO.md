# Demo runbook

Everything needed to run, check and demo tickwatch. The engine is already deployed and running; nothing has to be started for the demo.

| What | Where |
| --- | --- |
| Engine API | https://engine-production-43128018.up.railway.app |
| API description for agents | https://engine-production-43128018.up.railway.app/openapi.json |
| Trader UI | https://tickwatch-six.vercel.app |
| Code | this repository; `README.md` has the design (levels, rule lookup, duplicates, credits) |

## Before 19:12 (code freeze)

1. Make this repository public: GitHub, Settings, Danger Zone, Change visibility.
2. Submit the API URL, the repository URL and the README.
3. Do not push after 19:12.

## One-time setup on your laptop (about 5 minutes)

You need Railway access only to restart the engine with `kill -9` at the demo, read logs, or redeploy.

1. Open the Railway invite link you were sent privately and sign in (GitHub sign-in works). It adds you to the `tickwatch` project as a member.
2. Install the CLI and log in:
   ```bash
   npm install -g @railway/cli
   railway login
   ```
3. In a clone of this repository, link it to the project:
   ```bash
   railway link        # pick project "tickwatch", environment "production", service "engine"
   ```
4. Register an SSH key so you can run commands inside the engine container:
   ```bash
   ssh-keygen -t ed25519          # only if you have no key in ~/.ssh yet; press Enter for the defaults
   railway ssh keys add
   ```
5. Connect once by hand to accept the server's host key (type `yes` when asked), then `exit`:
   ```bash
   railway ssh --service engine
   ```
6. Try the demo command now, not for the first time on stage:
   ```bash
   railway ssh --service engine -- sh -c 'P=$(pidof tickwatch); kill -9 $P; sleep 3; echo "killed $P, now running as $(pidof tickwatch)"'
   ```
   It prints two different process ids, and the API answers again within a couple of seconds.

## Demo script (about 4 minutes)

1. **Open the UI.** The header says "Engine live". Set Trader ID to something fresh, for example `demo-1`.
2. **Alert assistant.** In the box at the top of New alert, type `Alert me when BTC is above 1` and press Enter. It answers "I set an alert for BTC/USD price above 1." and within seconds the alert lands under Fired with the price and the tick time. Point out it fired once and will not fire again while the condition stays true. Other phrases it understands: `EUR/USD drops below 1.07`, `ETH 5min RSI under 30`, `gold crosses above sma 50 hourly`, `BTC dips 3% in an hour`, `MSFT earnings surprise above 5%`. Unclear text gets a reason, not a guess (try `BTC 100k`). It is a rule parser in the engine (`POST /users/{id}/assistant`), not a language model.
3. **Quick presets and the builder.** Click the preset "Oversold" (RSI under 30, 5min) and arm it. The engine builds 5-minute candles from ticks itself, warms RSI up from 500 historical candles, and updates it on every closed candle; `go run . check-indicators` shows its values match the API's on the same candles (worst difference 0.0004%). Show that each side of a condition can be Price, RSI, SMA, EMA, MACD, Bollinger, Change %, Number or Earnings, that "Add condition (AND)" adds to a group and "Add group (OR)" adds an alternative group.
4. **Backtests.** Pick "Closes above 20-day average" from More templates (AAPL, MSFT), arm it, and press "Run backtest" on its card under Watching: it lists the days in the last 30 trading days it would have fired. Then on the Oversold rule, keep "5min, 500 bars" and press "Run backtest": the engine replays recent 5-minute bars through the same indicator and rule code it runs live, and lists when it would have fired.
5. **Earnings filter.** Pick "Earnings surprise above 5%" from More templates (AAPL, MSFT) and arm it. Within seconds an alert lands for AAPL only: its latest report beat estimates by 6.06%, MSFT's by 3.6%. In the builder, any side of a condition can be "Earnings" with a report (latest, or up to 3 back) and a metric (surprise %, EPS actual, EPS estimate, EPS beat), so it combines with price and indicators, for example "EPS actual above EPS estimate and daily RSI under 45".
6. **Restart with kill -9.** Run the demo command from setup step 6. The UI dot turns red for a moment and back to green. Then show:
   - the rules are all still listed,
   - the alerts did not repeat (the always-true BTC rule still has exactly one alert),
   - a new rule still fires, because the stream reconnected.
7. **Validation for people and agents.** Show a bad request and its reason:
   ```bash
   curl -s -X POST https://engine-production-43128018.up.railway.app/users/demo-1/rules \
     -H 'Content-Type: application/json' \
     -d '{"symbols":["EUR/USD"],"condition":{"left":{"indicator":{"name":"rsi","interval":"13min"}},"op":"lt","right":{"value":30}}}'
   ```
   Answer: `condition.left.indicator.interval: unsupported interval "13min"; use one of 1min, 5min, 15min, 30min, 1h, 1day`.

## What to say if asked

- **How are rules found for a tick?** An index from symbol to rules. A tick only touches its own symbol's rules. Ticks are split across workers by symbol, so each symbol stays in order while symbols run in parallel. Load test: about 16,800 ticks per second across 3,000 rules.
- **How are duplicates prevented?** A rule fires when its condition goes from false to true. The alert and the rule state that says "already fired" are written in one SQLite transaction, so after `kill -9` either both are on disk or neither is, and the engine reloads that state before taking ticks.
- **How are credits spent?** One limiter for all REST calls, 600 per minute. On a 429 it waits for the next minute. Daily data is cached until the next daily close, fundamentals for 6 hours. Live prices come from the WebSocket and cost no REST credits.
- **Why does detected minus triggered look like 30 seconds?** The feed stamps every tick with the start of its minute. Each alert also has `received_at`; detected minus received is the engine's own time, a few milliseconds.
- **What is not done?** News alerts (the key has no news endpoint). Level 7 is built but was not load-tested with thousands of instruments.

## Run it yourself

```bash
# Go 1.27+
export TWELVEDATA_API_KEY=...          # never paste the key into chats or commits
go run . serve                          # http://localhost:8080, data in data/tickwatch.db
go test ./...
go run . check-indicators --symbol EUR/USD --interval 5min
```

Public evals (from the organizers' repository):

```bash
git clone https://github.com/twelvedata/hackathon-backend
cd hackathon-backend/evals
python3 run_evals.py --url https://engine-production-43128018.up.railway.app
python3 run_evals.py --url https://engine-production-43128018.up.railway.app --only stream --save-state state.json
# kill -9 the engine (setup step 6), then right away:
python3 run_evals.py --url https://engine-production-43128018.up.railway.app --after-restart state.json
```

Last full run against production: validation 8/8, CRUD 5/5, daily 13/13, fundamentals 3/3, stream 9/9, restart after a real `kill -9` 3/3.

The UI is one static file, `web/index.html`. It also works opened straight from disk, and `?api=<url>` points it at another engine.

## If something goes wrong

| Symptom | Do this |
| --- | --- |
| UI says "Engine unreachable" | `railway logs --service engine` and `railway status`; the container restarts the engine by itself within a second |
| Need to redeploy | from the repository root: `railway up --service engine --detach` (the build runs the tests first) |
| `railway ssh` says host key verification failed | run `railway ssh --service engine` once by hand and type `yes` |
| `kill -9` cannot be run on stage | Railway dashboard, service "engine", Restart; say it is a restart, not a kill -9 |
