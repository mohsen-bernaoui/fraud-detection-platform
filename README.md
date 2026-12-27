<p align="center"><img src="docs/banner.gif" alt="Fraud Desk" width="800"></p>

# Fraud Desk: real-time card payment fraud detection

[![CI](https://github.com/mohsen-bernaoui/fraud-detection-platform/actions/workflows/ci.yml/badge.svg)](https://github.com/mohsen-bernaoui/fraud-detection-platform/actions/workflows/ci.yml)

A shop sends a card payment. A Rust engine scores it and answers approve, hold or decline, with the reasons. Held and declined payments land in a review queue, where an analyst gives the verdict. Confirmed fraud blocks that card and device from then on.

The backend is Go and Rust microservices, and the analyst console is Angular. Every card, payment and merchant in it is simulated.

![The live view: attack buttons, flagged payments per minute and the latest decisions](docs/live.png)

## Run it

You need Docker.

```bash
docker compose up --build
```

Open <http://localhost:8400> and sign in as `analyst` or `admin` (password `demo1234`). A simulator is already sending payments. Press **Card testing**, **Stolen card abroad** or **Spending spree** and watch the engine react.

Traces are at <http://localhost:16690>. The first start builds every image and takes several minutes.

## What an analyst can do

- **Watch payments live**, each with its score and the rules that tripped.
- **Work the queue**, riskiest first. A case shows why it was flagged and what else that card or device did.
- **Preview a rule change** before saving it. The engine replays stored payments and shows how many known frauds it would catch and how many honest customers it would flag. Only an admin can save.

| Why a payment was flagged | What a rule change would do |
| --- | --- |
| ![A declined payment with its three reasons and the model's estimate](docs/case.png) | ![A preview comparing current and proposed rule outcomes](docs/rules.png) |

## A second opinion from a model

Each payment also gets an estimate from a small model, shown on the case beside the rules' reasons. It is
advisory: it changes no decision and the merchant never sees it. On 3,000 held-out invented payments, flagging as
many as the rules do, it found 56 of 88 frauds against the rules' 47. The data is simulated, so this shows the
pipeline, not real-world accuracy. See the [model card](ml/MODEL_CARD.md).

Python trains it and Rust applies it. A test checks that both give the same estimate for every held-out payment.

## Architecture

```mermaid
flowchart LR
    shop([Shop or simulator]) -->|REST, API key| gw
    analyst([Analyst]) -->|REST and live stream| gw

    gw[Traefik gateway] --> web[Angular console<br/>nginx]
    gw --> payments[payments<br/>Go]
    gw --> cases[cases<br/>Go]

    payments -->|gRPC: score| engine[risk engine<br/>Rust]
    cases -->|gRPC: rules, what-if| engine

    payments -->|payment.scored| mq[(RabbitMQ)]
    mq --> cases
    cases -->|case.resolved| mq
    mq --> engine

    payments --- db[(YugabyteDB<br/>one database per service)]
    cases --- db
    engine --- db
```

| Part | Technology |
| --- | --- |
| Risk engine | Rust, tonic (gRPC), sqlx, lapin |
| Payment and review services | Go, `net/http`, pgx, goose, JWT |
| Console | Angular 22 (signals, zoneless), spartan/ui, Tailwind 4 |
| Messaging | RabbitMQ quorum queues with dead-lettering |
| Database | YugabyteDB (distributed SQL, PostgreSQL protocol) |
| Gateway | Traefik: routing, rate limits, security headers |
| Tracing | OpenTelemetry and Jaeger |
| Delivery | Docker Compose, Kubernetes (kustomize), GitHub Actions, GHCR |

## How it behaves when things go wrong

| Situation | What happens |
| --- | --- |
| The shop retries a payment | Each request carries an `Idempotency-Key`. A retry gets the first answer back, and the same key with a different payment is refused. |
| The engine is down or slow | The payment is held for review. It is never approved because nobody checked it. |
| The broker is down | Payments are still scored. Each event is saved in the same transaction as the decision it reports (an outbox) and published when the broker returns. |
| A message arrives twice | It makes one case. |
| A message can never be stored | It goes to a dead-letter queue. During a database outage, messages wait. |
| A burst hits one card at once | Each payment is written before the card's history is counted, so the burst cannot slip through an empty window. |
| Two analysts decide the same case | The second is told that someone else resolved it. |

One payment can be followed across the three services that handle it:

![A trace in Jaeger running from the payments service through the Rust engine to the review service](docs/trace.png)

## Send a payment yourself

```bash
curl http://localhost:8400/api/payments \
  -H 'Content-Type: application/json' \
  -H 'X-API-Key: demo-merchant-key' \
  -H 'Idempotency-Key: order-1001' \
  -d '{"card_token":"tok_1","card_last4":"4242","device_id":"dev_1",
       "merchant_category":"gift_cards","country":"TN","amount_cents":15000}'
```

```json
{"payment_id":"…","action":"approve","score":20,"reasons":[{"rule":"risky_category","detail":"€150.00 at a cash-like merchant","points":20}]}
```

A score of 40 or more holds the payment, 80 or more declines it.

## Tests

CI runs on every push to `main` and on every pull request:

- **Rust**: rule unit tests, and tests against a real YugabyteDB.
- **Go**: integration tests against real YugabyteDB and RabbitMQ, with the race detector.
- **Angular**: unit tests and a production build.
- **Model**: Python tests, and a fresh training run must still match the committed weights.
- **End to end**: Playwright drives the whole platform in Docker, with [axe](https://github.com/dequelabs/axe-core) accessibility checks in light and dark themes.
- **Kubernetes**: deploys to a `kind` cluster and sends a payment through it.
- **Dependencies**: `govulncheck`, `cargo audit` and `npm audit`.

When all of that passes on `main`, the images are published to GHCR.

To run the database and broker tests yourself, start those two services and then follow the test steps in [ci.yml](.github/workflows/ci.yml):

```bash
docker compose -f docker-compose.yml -f docker-compose.dev.yml up -d --wait db broker
```

## Run it on Kubernetes

With Docker, [kind](https://kind.sigs.k8s.io/), `kubectl` and `openssl`:

```bash
sh deploy/kind.sh
kubectl -n fraud-detection port-forward svc/gateway 8400:8080
```

The manifests in `deploy/` run two replicas each of the payment and review services. The application containers run without root on read-only file systems, and secrets are generated on the first deploy.

## Limits

This is a portfolio project, built to run on one machine.

- The rules are written by hand and make every decision. The model only advises, and has been tested on invented data alone.
- The database and the broker are single nodes.
- If the payments service dies between saving a payment and scoring it, the payment stays unscored until the shop retries.
- If the engine answers after the one second timeout, the payment is held while the engine's history records its own decision.
- The live view is best effort, so the console also re-reads the list every few seconds.
- Passwords and keys in the Compose file are for local runs only. Without `JWT_SECRET`, restarting the review service signs everyone out.

## Licence

[MIT](LICENSE)
