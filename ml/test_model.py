import json

from generate import dataset
from train import HOLDOUT, METRICS, MODEL, inputs


def test_the_same_seed_gives_the_same_payments():
    assert dataset(200, seed=5) == dataset(200, seed=5)


def test_a_first_payment_has_no_usual_amount_to_compare_with():
    row = dataset(1, seed=1)[0][0] | {"card_history": 0, "card_average_cents": 0}
    values = inputs(row)
    assert values[3] == 0.0 and values[4] == 1.0


def test_the_model_ranks_frauds_far_better_than_guessing():
    metrics = json.loads(METRICS.read_text())
    assert metrics["average_precision"] > 10 * metrics["average_precision_of_guessing"]


def test_the_suspicious_signs_all_raise_the_chance():
    weights = json.loads(MODEL.read_text())["weights"]
    for name in ("extra_payments", "extra_cards", "amount_vs_usual", "recent_country_change", "new_device",
                 "risky_category"):
        assert weights[name] > 0, name


def test_held_out_payments_are_not_the_training_ones():
    held_out = [r["features"] for r in json.loads(HOLDOUT.read_text())]
    trained = dataset(len(held_out), seed=11)[0]
    assert held_out != trained
