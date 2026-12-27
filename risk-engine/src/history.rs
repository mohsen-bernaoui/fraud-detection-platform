//! Simulated past payments with a known outcome, so a what-if has something to measure on the
//! first day. Honest customers who look odd and frauds that slip past are in there on purpose:
//! without them no threshold would ever have a cost.

use crate::rules::Features;

fn amount(i: i64) -> i64 {
    2_000 + (i * 3_700) % 18_000
}

fn usual(i: i64) -> Features {
    Features {
        card_payments_10m: 1,
        device_cards_10m: 1,
        amount_cents: amount(i),
        card_history: 8,
        card_average_cents: amount(i),
        ..Features::default()
    }
}

/// Every snapshot, and whether it really was fraud.
pub fn labelled() -> Vec<(Features, bool)> {
    let mut all = Vec::new();
    for i in 0..240 {
        let extra = i64::from(i % 17 == 0);
        all.push((
            Features {
                card_payments_10m: 1 + extra,
                new_device: i % 23 == 0,
                ..usual(i)
            },
            false,
        ));
    }
    for i in 0..24 {
        // Travellers, big purchases, new phones, presents and busy shoppers.
        all.push((
            Features {
                minutes_since_other_country: Some(30 + (i * 53) % 600),
                ..usual(i)
            },
            false,
        ));
        all.push((
            Features {
                amount_cents: amount(i) * (3 + i % 7),
                ..usual(i)
            },
            false,
        ));
        all.push((
            Features {
                new_device: true,
                amount_cents: 20_000 + i * 2_500,
                ..usual(i)
            },
            false,
        ));
        all.push((
            Features {
                risky_category: true,
                amount_cents: 4_000 + i * 1_200,
                ..usual(i)
            },
            false,
        ));
        all.push((
            Features {
                card_payments_10m: 2 + i % 5,
                ..usual(i)
            },
            false,
        ));
    }
    for i in 0..30 {
        // Card testing: small amounts, one device working through stolen cards.
        all.push((
            Features {
                device_cards_10m: 2 + i % 8,
                amount_cents: 100 + i * 7,
                ..usual(i)
            },
            true,
        ));
        // A stolen card used abroad.
        let stolen = Features {
            minutes_since_other_country: Some(2 + (i * 7) % 90),
            new_device: true,
            amount_cents: 20_000 + (i * 4_100) % 90_000,
            ..usual(i)
        };
        all.push((stolen, true));
        // Emptying a card into gift cards.
        all.push((
            Features {
                card_payments_10m: 3 + i % 9,
                risky_category: true,
                amount_cents: 15_000,
                ..usual(i)
            },
            true,
        ));
    }
    all
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::rules::{Action, Setting, default_settings, evaluate};

    /// (frauds caught, honest payments flagged)
    fn tally(settings: &[Setting]) -> (usize, usize) {
        let flagged: Vec<bool> = labelled()
            .into_iter()
            .filter(|(features, _)| evaluate(features, settings).action != Action::Approve)
            .map(|(_, fraud)| fraud)
            .collect();
        (
            flagged.iter().filter(|f| **f).count(),
            flagged.iter().filter(|f| !**f).count(),
        )
    }

    #[test]
    fn the_default_rules_catch_most_frauds_and_pay_for_it_with_some_honest_ones() {
        let frauds = labelled().iter().filter(|(_, fraud)| *fraud).count();
        let (caught, honest) = tally(&default_settings());
        assert!(
            caught > frauds * 3 / 4 && caught < frauds,
            "caught {caught} of {frauds}"
        );
        assert!(
            honest > 0 && honest < 40,
            "{honest} honest payments flagged"
        );
    }

    #[test]
    fn a_stricter_threshold_catches_more_and_flags_more() {
        let mut stricter = default_settings();
        stricter
            .iter_mut()
            .find(|s| s.id == "velocity")
            .unwrap()
            .threshold = 3;
        let (before, after) = (tally(&default_settings()), tally(&stricter));
        assert!(
            after.0 > before.0 && after.1 > before.1,
            "{before:?} then {after:?}"
        );
    }
}
