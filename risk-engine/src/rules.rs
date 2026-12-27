//! The scoring rules. Pure functions over a snapshot of features, so that scoring and
//! what-if replay run exactly the same code.

use serde::{Deserialize, Serialize};

pub const REVIEW_AT: i32 = 40;
pub const DECLINE_AT: i32 = 80;

/// What the engine knew about a payment when it scored it.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
pub struct Features {
    /// Payments on this card in the last 10 minutes, this one included.
    pub card_payments_10m: i64,
    /// Different cards used on this device in the last 10 minutes, this one included.
    pub device_cards_10m: i64,
    pub amount_cents: i64,
    /// Earlier approved payments on this card, and their average amount.
    pub card_history: i64,
    pub card_average_cents: i64,
    /// Minutes since this card was last approved in a different country.
    pub minutes_since_other_country: Option<i64>,
    pub new_device: bool,
    pub risky_category: bool,
    pub blocklisted: bool,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Action {
    Approve,
    Review,
    Decline,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct Reason {
    pub rule: String,
    pub detail: String,
    pub points: i32,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Verdict {
    pub action: Action,
    pub score: i32,
    pub reasons: Vec<Reason>,
    /// The model's advisory estimate, 0 to 100. Nothing below reads it to decide anything.
    pub model_risk: i32,
}

/// The part of a rule an administrator can change.
#[derive(Debug, Clone, PartialEq)]
pub struct Setting {
    pub id: String,
    pub threshold: i64,
    pub points: i32,
    pub enabled: bool,
}

/// The fixed part of a rule.
pub struct Definition {
    pub id: &'static str,
    pub name: &'static str,
    pub description: &'static str,
    pub threshold_label: &'static str,
    pub default_threshold: i64,
    pub default_points: i32,
}

pub const DEFINITIONS: &[Definition] = &[
    Definition {
        id: "card_testing",
        name: "One device, many cards",
        description: "Bots try stolen cards one after another from the same device.",
        threshold_label: "Different cards in 10 minutes",
        default_threshold: 3,
        default_points: 80,
    },
    Definition {
        id: "velocity",
        name: "Many payments at once",
        description: "A card that suddenly pays again and again.",
        threshold_label: "Payments in 10 minutes",
        default_threshold: 5,
        default_points: 45,
    },
    Definition {
        id: "country_jump",
        name: "Country changed too fast",
        description: "Approved in one country, then used in another shortly after.",
        threshold_label: "Minutes between countries",
        default_threshold: 60,
        default_points: 45,
    },
    Definition {
        id: "amount_spike",
        name: "Far above the usual amount",
        description: "Compared with the card's average, once it has five approved payments.",
        threshold_label: "Times the card's average",
        default_threshold: 5,
        default_points: 30,
    },
    Definition {
        id: "new_device",
        name: "New device, large amount",
        description: "A known card on a device it has never used.",
        threshold_label: "Amount in euros",
        default_threshold: 300,
        default_points: 30,
    },
    Definition {
        id: "risky_category",
        name: "Cash-like merchant",
        description: "Gift cards, crypto and money transfers are hard to take back.",
        threshold_label: "Amount in euros",
        default_threshold: 100,
        default_points: 20,
    },
];

pub fn default_settings() -> Vec<Setting> {
    DEFINITIONS
        .iter()
        .map(|d| Setting {
            id: d.id.into(),
            threshold: d.default_threshold,
            points: d.default_points,
            enabled: true,
        })
        .collect()
}

fn euros(cents: i64) -> String {
    let whole = (cents / 100).to_string();
    let mut grouped = String::new();
    for (i, digit) in whole.chars().enumerate() {
        if i > 0 && (whole.len() - i).is_multiple_of(3) {
            grouped.push(',');
        }
        grouped.push(digit);
    }
    format!("€{grouped}.{:02}", cents % 100)
}

fn ago(minutes: i64) -> String {
    match minutes {
        0 => "less than a minute earlier".into(),
        1 => "1 minute earlier".into(),
        n => format!("{n} minutes earlier"),
    }
}

/// Returns why a rule fires on these features, or nothing when it does not.
fn explain(id: &str, f: &Features, threshold: i64) -> Option<String> {
    match id {
        "card_testing" => (f.device_cards_10m >= threshold).then(|| {
            format!(
                "{} different cards from this device in 10 minutes",
                f.device_cards_10m
            )
        }),
        "velocity" => (f.card_payments_10m >= threshold).then(|| {
            format!(
                "{} payments on this card in 10 minutes",
                f.card_payments_10m
            )
        }),
        "country_jump" => f
            .minutes_since_other_country
            .filter(|minutes| *minutes <= threshold)
            .map(|minutes| format!("Approved in another country {}", ago(minutes))),
        "amount_spike" => (f.card_history >= 5
            && f.card_average_cents > 0
            && f.amount_cents >= f.card_average_cents.saturating_mul(threshold))
        .then(|| {
            format!(
                "{} is {}× this card's average of {}",
                euros(f.amount_cents),
                f.amount_cents / f.card_average_cents,
                euros(f.card_average_cents)
            )
        }),
        "new_device" => (f.new_device && f.amount_cents >= threshold.saturating_mul(100))
            .then(|| format!("First time on this device, and {}", euros(f.amount_cents))),
        "risky_category" => (f.risky_category && f.amount_cents >= threshold.saturating_mul(100))
            .then(|| format!("{} at a cash-like merchant", euros(f.amount_cents))),
        _ => None,
    }
}

pub fn evaluate(features: &Features, settings: &[Setting]) -> Verdict {
    // A confirmed fraudster is refused outright; no rule setting can switch that off.
    if features.blocklisted {
        return Verdict {
            model_risk: crate::model::risk(features),
            action: Action::Decline,
            score: 100,
            reasons: vec![Reason {
                rule: "blocklist".into(),
                detail: "This card or device was confirmed as fraud".into(),
                points: 100,
            }],
        };
    }
    let reasons: Vec<Reason> = DEFINITIONS
        .iter()
        .filter_map(|d| {
            let setting = settings.iter().find(|s| s.id == d.id && s.enabled)?;
            let detail = explain(d.id, features, setting.threshold)?;
            Some(Reason {
                rule: d.id.into(),
                detail,
                points: setting.points,
            })
        })
        .collect();
    let score = reasons.iter().map(|r| r.points).sum::<i32>().min(100);
    let action = match score {
        s if s >= DECLINE_AT => Action::Decline,
        s if s >= REVIEW_AT => Action::Review,
        _ => Action::Approve,
    };
    Verdict {
        model_risk: crate::model::risk(features),
        action,
        score,
        reasons,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// An ordinary payment by a card with history: nothing should fire.
    fn ordinary() -> Features {
        Features {
            card_payments_10m: 1,
            device_cards_10m: 1,
            amount_cents: 4_000,
            card_history: 8,
            card_average_cents: 5_000,
            ..Features::default()
        }
    }

    fn run(features: Features) -> Verdict {
        evaluate(&features, &default_settings())
    }

    fn fired(verdict: &Verdict) -> Vec<&str> {
        verdict.reasons.iter().map(|r| r.rule.as_str()).collect()
    }

    #[test]
    fn an_ordinary_payment_is_approved_with_no_reasons() {
        let verdict = run(ordinary());
        assert_eq!((verdict.action, verdict.score), (Action::Approve, 0));
        assert!(verdict.reasons.is_empty());
    }

    #[test]
    fn velocity_fires_at_the_threshold_not_before() {
        assert!(
            fired(&run(Features {
                card_payments_10m: 4,
                ..ordinary()
            }))
            .is_empty()
        );
        let verdict = run(Features {
            card_payments_10m: 5,
            ..ordinary()
        });
        assert_eq!(fired(&verdict), ["velocity"]);
        assert_eq!(verdict.action, Action::Review);
        assert_eq!(
            verdict.reasons[0].detail,
            "5 payments on this card in 10 minutes"
        );
    }

    #[test]
    fn one_device_on_many_cards_is_declined() {
        let verdict = run(Features {
            device_cards_10m: 3,
            card_history: 0,
            card_average_cents: 0,
            amount_cents: 100,
            ..ordinary()
        });
        assert_eq!(fired(&verdict), ["card_testing"]);
        assert_eq!(verdict.action, Action::Decline);
    }

    #[test]
    fn amount_spike_needs_enough_history_to_judge() {
        let big = Features {
            amount_cents: 25_000,
            ..ordinary()
        };
        assert_eq!(fired(&run(big.clone())), ["amount_spike"]);
        assert!(
            fired(&run(Features {
                card_history: 4,
                ..big.clone()
            }))
            .is_empty()
        );
        assert_eq!(
            run(big).reasons[0].detail,
            "€250.00 is 5× this card's average of €50.00"
        );
    }

    #[test]
    fn a_fast_country_change_is_held_and_a_slow_one_is_not() {
        let soon = run(Features {
            minutes_since_other_country: Some(12),
            ..ordinary()
        });
        assert_eq!(
            (fired(&soon), soon.action),
            (vec!["country_jump"], Action::Review)
        );
        assert!(
            fired(&run(Features {
                minutes_since_other_country: Some(61),
                ..ordinary()
            }))
            .is_empty()
        );
    }

    #[test]
    fn the_reason_reads_well_for_zero_one_and_many_minutes() {
        let said = |m| {
            run(Features {
                minutes_since_other_country: Some(m),
                ..ordinary()
            })
            .reasons[0]
                .detail
                .clone()
        };
        assert_eq!(
            said(0),
            "Approved in another country less than a minute earlier"
        );
        assert_eq!(said(1), "Approved in another country 1 minute earlier");
        assert_eq!(said(12), "Approved in another country 12 minutes earlier");
    }

    #[test]
    fn new_device_and_risky_category_need_the_amount_too() {
        assert!(
            fired(&run(Features {
                new_device: true,
                ..ordinary()
            }))
            .is_empty()
        );
        assert!(
            fired(&run(Features {
                risky_category: true,
                ..ordinary()
            }))
            .is_empty()
        );
        let verdict = run(Features {
            new_device: true,
            risky_category: true,
            amount_cents: 30_000,
            card_average_cents: 10_000,
            ..ordinary()
        });
        assert_eq!(fired(&verdict), ["new_device", "risky_category"]);
        assert_eq!((verdict.score, verdict.action), (50, Action::Review));
    }

    #[test]
    fn points_add_up_to_a_decline_and_stop_at_one_hundred() {
        let verdict = run(Features {
            minutes_since_other_country: Some(3),
            new_device: true,
            amount_cents: 90_000,
            ..ordinary()
        });
        assert_eq!(
            fired(&verdict),
            ["country_jump", "amount_spike", "new_device"]
        );
        assert_eq!((verdict.score, verdict.action), (100, Action::Decline));
    }

    #[test]
    fn a_blocklisted_card_is_declined_whatever_the_rules_say() {
        let off: Vec<Setting> = default_settings()
            .into_iter()
            .map(|s| Setting {
                enabled: false,
                ..s
            })
            .collect();
        let verdict = evaluate(
            &Features {
                blocklisted: true,
                ..ordinary()
            },
            &off,
        );
        assert_eq!((verdict.action, verdict.score), (Action::Decline, 100));
        assert_eq!(fired(&verdict), ["blocklist"]);
    }

    #[test]
    fn a_disabled_rule_adds_nothing_and_a_changed_threshold_applies() {
        let burst = Features {
            card_payments_10m: 7,
            ..ordinary()
        };
        let mut settings = default_settings();
        settings
            .iter_mut()
            .find(|s| s.id == "velocity")
            .unwrap()
            .enabled = false;
        assert!(evaluate(&burst, &settings).reasons.is_empty());

        let mut settings = default_settings();
        settings
            .iter_mut()
            .find(|s| s.id == "velocity")
            .unwrap()
            .threshold = 8;
        assert!(evaluate(&burst, &settings).reasons.is_empty());
    }

    #[test]
    fn amounts_are_grouped_by_thousands() {
        assert_eq!(euros(5), "€0.05");
        assert_eq!(euros(99_999), "€999.99");
        assert_eq!(euros(144_600), "€1,446.00");
        assert_eq!(euros(123_456_789), "€1,234,567.89");
    }
}
