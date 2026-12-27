//! A second opinion on each payment from a model trained offline (`ml/`). It never changes the
//! decision: the rules decide, and an analyst sees this next to their reasons.

use std::sync::LazyLock;

use serde::Deserialize;

use crate::rules::Features;

#[derive(Deserialize)]
struct Model {
    intercept: f64,
    weights: Weights,
}

#[derive(Deserialize)]
struct Weights {
    extra_payments: f64,
    extra_cards: f64,
    amount: f64,
    amount_vs_usual: f64,
    no_history: f64,
    recent_country_change: f64,
    new_device: f64,
    risky_category: f64,
}

static MODEL: LazyLock<Model> = LazyLock::new(|| {
    serde_json::from_str(include_str!("model.json")).expect("model.json is written by ml/train.py")
});

/// The chance this payment is fraud, from 0 to 1. The inputs must match `inputs` in ml/train.py.
pub fn chance(f: &Features) -> f64 {
    let history = f.card_history > 0 && f.card_average_cents > 0;
    let usual = if history {
        (f.amount_cents as f64 / f.card_average_cents as f64).ln()
    } else {
        0.0
    };
    let w = &MODEL.weights;
    let total = MODEL.intercept
        + w.extra_payments * ((f.card_payments_10m - 1).max(0) as f64).ln_1p()
        + w.extra_cards * ((f.device_cards_10m - 1).max(0) as f64).ln_1p()
        + w.amount * (f.amount_cents as f64 / 1000.0).ln_1p()
        + w.amount_vs_usual * usual.clamp(-3.0, 3.0)
        + w.no_history * f64::from(u8::from(!history))
        + w.recent_country_change
            * f.minutes_since_other_country
                .map_or(0.0, |minutes| (-(minutes as f64) / 120.0).exp())
        + w.new_device * f64::from(u8::from(f.new_device))
        + w.risky_category * f64::from(u8::from(f.risky_category));
    1.0 / (1.0 + (-total).exp())
}

/// The same chance as a whole number out of 100, the way it is shown.
pub fn risk(f: &Features) -> i32 {
    (chance(f) * 100.0).round() as i32
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::rules::{Action, default_settings, evaluate};

    #[derive(Deserialize)]
    struct Row {
        features: Features,
        fraud: bool,
        chance: f64,
    }

    fn held_out() -> Vec<Row> {
        serde_json::from_str(include_str!("../tests/fixtures/model-holdout.json")).unwrap()
    }

    #[test]
    fn rust_gives_the_same_numbers_as_the_training_script() {
        for (n, row) in held_out().iter().enumerate() {
            let here = chance(&row.features);
            assert!(
                (here - row.chance).abs() < 1e-6,
                "row {n}: {here} against {}",
                row.chance
            );
        }
    }

    /// Both get to flag the same number of payments, so neither wins by flagging more.
    #[test]
    fn at_the_rules_own_alert_rate_the_model_finds_at_least_as_many_frauds() {
        let rows = held_out();
        let settings = default_settings();
        let flagged: Vec<&Row> = rows
            .iter()
            .filter(|r| evaluate(&r.features, &settings).action != Action::Approve)
            .collect();
        let by_rules = flagged.iter().filter(|r| r.fraud).count();

        let mut ranked: Vec<&Row> = rows.iter().collect();
        ranked.sort_by(|a, b| chance(&b.features).total_cmp(&chance(&a.features)));
        let by_model = ranked
            .iter()
            .take(flagged.len())
            .filter(|r| r.fraud)
            .count();

        let frauds = rows.iter().filter(|r| r.fraud).count();
        println!(
            "flagged {} of {}; frauds {frauds}: rules {by_rules}, model {by_model}",
            flagged.len(),
            rows.len()
        );
        assert!(by_model >= by_rules);
    }
}
