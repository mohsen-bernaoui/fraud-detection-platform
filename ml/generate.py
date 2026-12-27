"""Invented card payments with a known outcome, as the engine sees them when it scores them.

Honest customers who look odd and frauds that look ordinary are in there on purpose. No real data.
"""

import numpy as np


def payment(rng, **changed):
    """An ordinary payment from a known customer, with some things changed."""
    average = int(rng.lognormal(8.2, 0.7))  # about 36 euros
    row = {
        "card_payments_10m": 1 + int(rng.random() < 0.08),
        "device_cards_10m": 1 + int(rng.random() < 0.02),
        "amount_cents": max(100, int(average * rng.lognormal(0, 0.5))),
        "card_history": int(rng.integers(0, 30)),
        "card_average_cents": average,
        "minutes_since_other_country": None,
        "new_device": bool(rng.random() < 0.05),
        "risky_category": bool(rng.random() < 0.08),
        "blocklisted": False,
    }
    row.update(changed)
    if row["card_history"] == 0:
        row["card_average_cents"] = 0
        row["new_device"] = False
    return row


def honest(rng):
    kind = rng.random()
    if kind < 0.04:  # a traveller
        return payment(rng, minutes_since_other_country=int(rng.integers(60, 2000)))
    if kind < 0.07:  # a big purchase
        return payment(rng, amount_cents=int(rng.lognormal(10.6, 0.5)))
    if kind < 0.10:  # a new phone
        return payment(rng, new_device=True, card_history=int(rng.integers(3, 30)))
    if kind < 0.13:  # a busy shopper
        return payment(rng, card_payments_10m=int(rng.integers(2, 6)))
    return payment(rng)


def fraud(rng):
    kind = rng.random()
    if kind < 0.3:  # card testing: small amounts, one device working through cards
        return payment(rng, device_cards_10m=int(rng.integers(2, 10)), amount_cents=int(rng.integers(100, 900)),
                       card_history=int(rng.integers(0, 4)))
    if kind < 0.55:  # a stolen card used somewhere else
        return payment(rng, minutes_since_other_country=int(rng.integers(1, 180)), new_device=bool(rng.random() < 0.8),
                       amount_cents=int(rng.lognormal(10.3, 0.6)), card_history=int(rng.integers(3, 30)))
    if kind < 0.75:  # emptying a card into gift cards
        return payment(rng, card_payments_10m=int(rng.integers(2, 10)), risky_category=True,
                       amount_cents=int(rng.integers(8_000, 25_000)))
    # quiet fraud: only a little unusual
    average = int(rng.lognormal(8.2, 0.7))
    return payment(rng, card_average_cents=average, amount_cents=int(average * rng.uniform(1.5, 6)),
                   new_device=bool(rng.random() < 0.5), risky_category=bool(rng.random() < 0.3),
                   card_history=int(rng.integers(3, 30)))


def dataset(count, seed, fraud_share=0.03):
    """Returns (rows, labels). The same seed always gives the same data."""
    rng = np.random.default_rng(seed)
    labels = [bool(rng.random() < fraud_share) for _ in range(count)]
    return [fraud(rng) if is_fraud else honest(rng) for is_fraud in labels], labels
