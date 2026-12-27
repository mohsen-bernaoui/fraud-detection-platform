"""Trains the second-opinion model.

    python train.py          retrain and write the model, metrics and held-out rows
    python train.py --check  retrain and fail if the committed files no longer match

The model is a logistic regression so that Rust can apply it: the inputs below must match
`inputs` in risk-engine/src/model.rs, and a test there checks both give the same numbers.
"""

import json
import math
import sys
from pathlib import Path

from sklearn.linear_model import LogisticRegression
from sklearn.metrics import average_precision_score, roc_auc_score

from generate import dataset

ROOT = Path(__file__).resolve().parent.parent
MODEL = ROOT / "risk-engine/src/model.json"
HOLDOUT = ROOT / "risk-engine/tests/fixtures/model-holdout.json"
METRICS = ROOT / "ml/metrics.json"

NAMES = ["extra_payments", "extra_cards", "amount", "amount_vs_usual", "no_history", "recent_country_change",
         "new_device", "risky_category"]


def inputs(row):
    history = row["card_history"] > 0 and row["card_average_cents"] > 0
    minutes = row["minutes_since_other_country"]
    usual = math.log(row["amount_cents"] / row["card_average_cents"]) if history else 0.0
    return [
        math.log1p(max(row["card_payments_10m"] - 1, 0)),
        math.log1p(max(row["device_cards_10m"] - 1, 0)),
        math.log1p(row["amount_cents"] / 1000),
        min(max(usual, -3.0), 3.0),
        0.0 if history else 1.0,
        0.0 if minutes is None else math.exp(-minutes / 120),
        float(row["new_device"]),
        float(row["risky_category"]),
    ]


def build():
    train_rows, train_labels = dataset(40_000, seed=11)
    test_rows, test_labels = dataset(3_000, seed=12)
    model = LogisticRegression(max_iter=2000).fit([inputs(r) for r in train_rows], train_labels)
    chances = model.predict_proba([inputs(r) for r in test_rows])[:, 1]

    weights = {
        "trained_on": "generated data, ml/generate.py seed 11",
        "intercept": round(float(model.intercept_[0]), 6),
        "weights": {name: round(float(w), 6) for name, w in zip(NAMES, model.coef_[0])},
    }

    def chance(row):
        total = weights["intercept"] + sum(w * x for w, x in zip(weights["weights"].values(), inputs(row)))
        return 1 / (1 + math.exp(-total))

    holdout = [{"features": row, "fraud": label, "chance": round(chance(row), 9)}
               for row, label in zip(test_rows, test_labels)]
    metrics = {
        "payments_train": len(train_rows),
        "payments_test": len(test_rows),
        "frauds_test": sum(test_labels),
        "average_precision": round(float(average_precision_score(test_labels, chances)), 3),
        "average_precision_of_guessing": round(sum(test_labels) / len(test_labels), 3),
        "roc_auc": round(float(roc_auc_score(test_labels, chances)), 3),
    }
    return {
        MODEL: json.dumps(weights, indent=2) + "\n",
        HOLDOUT: "[\n" + ",\n".join(json.dumps(r, separators=(",", ":")) for r in holdout) + "\n]\n",
        METRICS: json.dumps(metrics, indent=2) + "\n",
    }


def differs(old, new):
    """True when two JSON documents differ by more than the last digits of a float."""
    if isinstance(old, dict):
        return old.keys() != new.keys() or any(differs(old[k], new[k]) for k in old)
    if isinstance(old, list):
        return len(old) != len(new) or any(map(differs, old, new))
    if isinstance(old, float):
        return abs(old - new) > 1e-4
    return old != new


def main():
    files = build()
    if "--check" in sys.argv:
        stale = [p.name for p, text in files.items()
                 if not p.exists() or differs(json.loads(p.read_text(encoding="utf-8")), json.loads(text))]
        if stale:
            sys.exit(f"out of date, run train.py: {', '.join(stale)}")
        print("committed model, metrics and held-out rows match a fresh run")
        return
    for path, text in files.items():
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8", newline="\n")
    print(files[METRICS])


if __name__ == "__main__":
    main()
