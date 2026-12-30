# surge

A small HTTP load testing tool in Go, with no dependencies outside the standard library.

- **Two load models:** a fixed number of users (closed) or a fixed request rate (open)
- **Stages** to ramp the load up and down
- **Scenarios** with weighted requests and CSV data
- **Thresholds** that fail the run, for use in CI
- **Distributed mode** to split one test over several machines

## Install

Needs Go 1.27.5 or newer.

```sh
git clone https://github.com/tu-hm/surge
cd surge
go build ./cmd/surge
```

## Usage

To try the examples, start the included test server in another terminal:

```sh
go run ./cmd/toyserver -delay 5ms -jitter 20ms
```

**Closed model:** 20 users, each waiting for a response before sending the next request.

```sh
./surge run --url http://localhost:8080 --vus 20 --duration 10s
```

**Open model:** start 200 requests per second, however fast the server responds.

```sh
./surge run --url http://localhost:8080 --model open --rate 200 --duration 10s
```

**Stages:** ramp to 200 req/s, hold, then ramp down.

```sh
./surge run --url http://localhost:8080 --model open --stages 5s:200,10s:200,5s:0
```

**POST with thresholds and JSON output:**

```sh
./surge run --url http://localhost:8080/checkout \
  --method POST --header "Content-Type: application/json" --body '{"user": "an"}' \
  --threshold "p95<300ms" --threshold "errors<1%" \
  --out results.json
```

The output format is described in [results.schema.json](results.schema.json).

Run `./surge run -h` to list every flag.

### Scenario

```sh
./surge run --scenario examples/scenario.json --vus 20
```

A scenario picks requests by weight and fills each `{{column}}` from the next CSV row:

```json
{
  "requests": [
    {"name": "browse", "weight": 80, "url": "http://localhost:8080/items?page={{page}}"},
    {"name": "search", "weight": 20, "url": "http://localhost:8080/search?q={{term}}"}
  ],
  "data": "users.csv",
  "thresholds": ["p95<300ms", "errors<1%"]
}
```

The `data` path is relative to the scenario file.

### Distributed

Start the coordinator, then one agent per machine. The coordinator and agents must be able to reach each other.

```sh
# on 10.0.0.1
./surge coordinator --agents 2 --url http://target:8080 --model open --rate 2000

# on each of the 2 agent machines
./surge agent --coordinator http://10.0.0.1:9000
```

Rate, users and max in-flight are totals, split over the agents.

## Exit codes

| Code | Meaning |
|------|---------|
| 0 | Finished, all thresholds passed |
| 1 | A threshold failed |
| 2 | Invalid flags or scenario, or the results file could not be written |
| 3 | Interrupted, or a distributed run failed |

## Development

```sh
go test ./...
```
