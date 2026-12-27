# Model card: second opinion on card payments

**What it does.** Gives each payment a chance of being fraud, shown to analysts as a number out of 100.

**What it does not do.** It never approves, declines or holds a payment. The rules do that. The merchant never sees it.

**Model.** Logistic regression on eight inputs taken from the features the rules already read: recent payments on
the card, cards on the device, amount, amount against the card's usual, no history, a recent change of country,
new device, risky category. Trained in Python, applied in Rust from [`model.json`](../risk-engine/src/model.json).

**Data.** Invented by [`generate.py`](generate.py) with fixed seeds: 40,000 payments to train, 3,000 held out,
about 3% fraud. No real payments were used.

**On the 3,000 held out** ([`metrics.json`](metrics.json); 88 are frauds)

| Measure | Model | Guessing |
| --- | --- | --- |
| Average precision | 0.761 | 0.029 |
| ROC AUC | 0.968 | 0.5 |

Flagging 73 payments, the number the default rules flag, the model finds 56 frauds and the rules find 47.

**Read this before quoting any number.** The data was written by the same person who chose the inputs, so the
model is learning patterns that were put there. These figures show the pipeline works. They say nothing about
real fraud.

**Before trusting it with decisions** it would need real labelled payments, a period of running beside the rules
with analysts' verdicts compared against both, checks for unfair effects on travellers and new customers, and
monitoring for drift.

**Checks.** `pytest` in this folder; `python train.py --check` fails if the committed model is not what the script
produces; a Rust test compares Rust's numbers with Python's on every held-out payment.
