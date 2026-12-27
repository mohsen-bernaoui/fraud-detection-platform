//! Everything the engine keeps. There is no state in memory, so several engines can run side by side.

use crate::history;
use crate::rules::{self, Action, DEFINITIONS, Features, Reason, Setting, Verdict};
use futures_util::future::try_join_all;
use sqlx::{PgPool, Row, postgres::PgPoolOptions, types::Json};
use std::time::Duration;
use time::OffsetDateTime;

pub type Result<T> = std::result::Result<T, sqlx::Error>;

const RISKY_CATEGORIES: [&str; 3] = ["gift_cards", "crypto", "money_transfer"];
/// How many past decisions a what-if replays: those with a known outcome first, then the latest.
const WHAT_IF_SAMPLE: i64 = 2000;

#[derive(Debug, Clone)]
pub struct Payment {
    pub id: String,
    pub card_token: String,
    pub device_id: String,
    pub category: String,
    pub country: String,
    pub amount_cents: i64,
    pub at: OffsetDateTime,
}

#[derive(Debug, Clone)]
pub struct StoredRule {
    pub setting: Setting,
    pub version: i32,
}

#[derive(Debug, Default, PartialEq)]
pub struct Outcome {
    pub approved: i32,
    pub held: i32,
    pub declined: i32,
    pub frauds_caught: i32,
    pub honest_flagged: i32,
}

#[derive(Debug, Default)]
pub struct WhatIf {
    pub sample: i32,
    pub frauds_total: i32,
    pub current: Outcome,
    pub proposed: Outcome,
}

#[derive(Debug)]
pub enum UpdateError {
    UnknownRule,
    Stale,
    Database(sqlx::Error),
}

#[derive(Clone)]
pub struct Store {
    pool: PgPool,
}

impl Outcome {
    fn count(&mut self, action: Action, label: Option<&str>) {
        match action {
            Action::Approve => self.approved += 1,
            Action::Review => self.held += 1,
            Action::Decline => self.declined += 1,
        }
        if action != Action::Approve {
            match label {
                Some("fraud") => self.frauds_caught += 1,
                Some("legitimate") => self.honest_flagged += 1,
                _ => {}
            }
        }
    }
}

fn action_name(action: Action) -> &'static str {
    match action {
        Action::Approve => "approve",
        Action::Review => "review",
        Action::Decline => "decline",
    }
}

/// The pool is this size from start to finish. A YugabyteDB connection loads the catalog on its
/// first queries, which takes longer than a payment may wait, so none are opened under load or
/// replaced for their age.
const CONNECTIONS: u32 = 10;

impl Store {
    pub async fn connect(url: &str) -> Result<Self> {
        let pool = PgPoolOptions::new()
            .max_connections(CONNECTIONS)
            .min_connections(CONNECTIONS)
            .max_lifetime(None)
            .idle_timeout(None)
            .acquire_timeout(Duration::from_secs(5))
            .connect(url)
            .await?;
        // YugabyteDB has no advisory locks by default, and one engine migrating at a time is enough.
        let mut migrator = sqlx::migrate!();
        migrator.set_locking(false);
        // Without that lock, engines started together on an empty database collide. The losers
        // try again and find the work done.
        for attempt in 1.. {
            match migrator.run(&pool).await {
                Ok(()) => break,
                Err(error) if attempt < 8 => {
                    tracing::warn!(%error, "migration collided, retrying");
                    tokio::time::sleep(Duration::from_millis(300 * attempt)).await;
                }
                Err(error) => return Err(sqlx::Error::Migrate(Box::new(error))),
            }
        }

        for rule in DEFINITIONS {
            sqlx::query("INSERT INTO rules (id, threshold, points) VALUES ($1, $2, $3) ON CONFLICT (id) DO NOTHING")
                .bind(rule.id)
                .bind(rule.default_threshold)
                .bind(rule.default_points)
                .execute(&pool)
                .await?;
        }
        Ok(Self { pool })
    }

    /// Runs the real scoring path once per connection, so the first payments after a start
    /// are not the ones that pay for loading the catalog.
    pub async fn warm_up(&self) -> Result<()> {
        let at = OffsetDateTime::now_utc();
        let payments: Vec<Payment> = (0..CONNECTIONS)
            .map(|n| Payment {
                id: format!("warm-up-{}-{n}", at.unix_timestamp_nanos()),
                card_token: "warm-up".into(),
                device_id: "warm-up".into(),
                category: "groceries".into(),
                country: "TN".into(),
                amount_cents: 1,
                at,
            })
            .collect();
        let scored = try_join_all(payments.iter().map(|p| self.score(p))).await;
        let ids: Vec<&str> = payments.iter().map(|p| p.id.as_str()).collect();
        sqlx::query("DELETE FROM history WHERE payment_id = ANY($1)")
            .bind(ids)
            .execute(&self.pool)
            .await?;
        scored.map(|_| ())
    }

    /// Connections open right now.
    pub fn connections(&self) -> u32 {
        self.pool.size()
    }

    /// Gives 500 demo cards a month of ordinary history. The simulator uses the same formulas.
    pub async fn seed_demo(&self) -> Result<()> {
        sqlx::query(
            "INSERT INTO history (payment_id, card_token, device_id, category, country, amount_cents, at, score, action, reasons)
             SELECT 'seed-' || c || '-' || n,
                    'tok_demo_' || lpad(c::text, 3, '0'),
                    'dev_demo_' || lpad(c::text, 3, '0'),
                    'groceries',
                    (ARRAY['TN','FR','DE','IT','ES'])[1 + c % 5],
                    (2000 + (c * 3700) % 18000) * (90 + (n * 7) % 21) / 100,
                    now() - make_interval(days => n * 3, mins => c),
                    0, 'approve', '[]'::jsonb
             FROM generate_series(0, 499) AS c, generate_series(1, 8) AS n
             ON CONFLICT (payment_id) DO NOTHING",
        )
        .execute(&self.pool)
        .await?;
        self.seed_labelled().await
    }

    /// Past decisions whose outcome is known. They use cards of their own, so they never count
    /// towards a live payment.
    async fn seed_labelled(&self) -> Result<()> {
        let done = sqlx::query("SELECT 1 FROM history WHERE payment_id = 'hist-0'")
            .fetch_optional(&self.pool)
            .await?;
        if done.is_some() {
            return Ok(());
        }
        let settings = rules::default_settings();
        let mut tx = self.pool.begin().await?;
        // Written last to first: hist-0 marks that all of them are there.
        for (n, (features, fraud)) in history::labelled().into_iter().enumerate().rev() {
            let verdict = rules::evaluate(&features, &settings);
            sqlx::query(
                "INSERT INTO history (payment_id, card_token, device_id, category, country, amount_cents, at, features, score, action, reasons, label)
                 VALUES ($1, $2, $3, $4, 'TN', $5, now() - make_interval(mins => $6), $7, $8, $9, $10, $11)
                 ON CONFLICT (payment_id) DO NOTHING",
            )
            .bind(format!("hist-{n}"))
            .bind(format!("tok_hist_{n}"))
            .bind(format!("dev_hist_{n}"))
            .bind(if features.risky_category { "gift_cards" } else { "groceries" })
            .bind(features.amount_cents)
            .bind(60 + n as i32 * 90)
            .bind(Json(&features))
            .bind(verdict.score)
            .bind(action_name(verdict.action))
            .bind(Json(&verdict.reasons))
            .bind(if fraud { "fraud" } else { "legitimate" })
            .execute(&mut *tx)
            .await?;
        }
        tx.commit().await
    }

    /// Scores a payment once. A retry with the same id gets the first answer back.
    pub async fn score(&self, payment: &Payment) -> Result<Verdict> {
        // Written and committed before anything is counted: of N payments arriving together,
        // the k-th to commit sees at least k, so a burst cannot all read an empty window.
        let inserted = sqlx::query(
            "INSERT INTO history (payment_id, card_token, device_id, category, country, amount_cents, at)
             VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (payment_id) DO NOTHING",
        )
        .bind(&payment.id)
        .bind(&payment.card_token)
        .bind(&payment.device_id)
        .bind(&payment.category)
        .bind(&payment.country)
        .bind(payment.amount_cents)
        .bind(payment.at)
        .execute(&self.pool)
        .await?;
        if inserted.rows_affected() == 0
            && let Some(verdict) = self.stored(&payment.id).await?
        {
            return Ok(verdict);
        }

        let features = self.features(payment).await?;
        let settings: Vec<Setting> = self.rules().await?.into_iter().map(|r| r.setting).collect();
        let verdict = rules::evaluate(&features, &settings);
        let saved = sqlx::query(
            "UPDATE history SET features = $2, score = $3, action = $4, reasons = $5
             WHERE payment_id = $1 AND action IS NULL",
        )
        .bind(&payment.id)
        .bind(Json(&features))
        .bind(verdict.score)
        .bind(action_name(verdict.action))
        .bind(Json(&verdict.reasons))
        .execute(&self.pool)
        .await?;
        if saved.rows_affected() == 0
            && let Some(first) = self.stored(&payment.id).await?
        {
            return Ok(first);
        }
        Ok(verdict)
    }

    async fn stored(&self, payment_id: &str) -> Result<Option<Verdict>> {
        let row = sqlx::query("SELECT action, score, reasons, features FROM history WHERE payment_id = $1 AND action IS NOT NULL")
            .bind(payment_id)
            .fetch_optional(&self.pool)
            .await?;
        row.map(|row| {
            let action = match row.try_get::<String, _>("action")?.as_str() {
                "decline" => Action::Decline,
                "review" => Action::Review,
                _ => Action::Approve,
            };
            let reasons: Json<Vec<Reason>> = row.try_get("reasons")?;
            Ok(Verdict {
                action,
                score: row.try_get("score")?,
                reasons: reasons.0,
                model_risk: crate::model::risk(&row.try_get::<Json<Features>, _>("features")?.0),
            })
        })
        .transpose()
    }

    async fn features(&self, payment: &Payment) -> Result<Features> {
        let row = sqlx::query(
            "SELECT
               (SELECT count(*) FROM history WHERE card_token = $1 AND at > $4 - interval '10 minutes') AS card_payments,
               (SELECT count(DISTINCT card_token) FROM history WHERE device_id = $2 AND at > $4 - interval '10 minutes') AS device_cards,
               (SELECT count(*) FROM history WHERE card_token = $1 AND action = 'approve' AND payment_id <> $3) AS card_history,
               (SELECT coalesce(avg(amount_cents), 0)::bigint FROM history WHERE card_token = $1 AND action = 'approve' AND payment_id <> $3) AS card_average,
               (SELECT max(at) FROM history WHERE card_token = $1 AND country <> $5 AND action = 'approve' AND payment_id <> $3) AS other_country_at,
               EXISTS (SELECT 1 FROM history WHERE card_token = $1 AND device_id = $2 AND action = 'approve' AND payment_id <> $3) AS known_device,
               EXISTS (SELECT 1 FROM blocklist WHERE (kind = 'card' AND value = $1) OR (kind = 'device' AND value = $2)) AS blocked",
        )
        .bind(&payment.card_token)
        .bind(&payment.device_id)
        .bind(&payment.id)
        .bind(payment.at)
        .bind(&payment.country)
        .fetch_one(&self.pool)
        .await?;

        let card_history: i64 = row.try_get("card_history")?;
        let other_country_at: Option<OffsetDateTime> = row.try_get("other_country_at")?;
        Ok(Features {
            card_payments_10m: row.try_get("card_payments")?,
            device_cards_10m: row.try_get("device_cards")?,
            amount_cents: payment.amount_cents,
            card_history,
            card_average_cents: row.try_get("card_average")?,
            minutes_since_other_country: other_country_at
                .map(|at| (payment.at - at).whole_minutes().max(0)),
            new_device: card_history > 0 && !row.try_get::<bool, _>("known_device")?,
            risky_category: RISKY_CATEGORIES.contains(&payment.category.as_str()),
            blocklisted: row.try_get("blocked")?,
        })
    }

    /// The rules in the order they are defined.
    pub async fn rules(&self) -> Result<Vec<StoredRule>> {
        let rows = sqlx::query("SELECT id, threshold, points, enabled, version FROM rules")
            .fetch_all(&self.pool)
            .await?;
        let mut rules = Vec::with_capacity(rows.len());
        for row in rows {
            rules.push(StoredRule {
                setting: Setting {
                    id: row.try_get("id")?,
                    threshold: row.try_get("threshold")?,
                    points: row.try_get("points")?,
                    enabled: row.try_get("enabled")?,
                },
                version: row.try_get("version")?,
            });
        }
        rules.sort_by_key(|r| DEFINITIONS.iter().position(|d| d.id == r.setting.id));
        Ok(rules)
    }

    pub async fn update_rule(
        &self,
        change: &Setting,
        version: i32,
    ) -> std::result::Result<StoredRule, UpdateError> {
        if !DEFINITIONS.iter().any(|d| d.id == change.id) {
            return Err(UpdateError::UnknownRule);
        }
        let updated = sqlx::query(
            "UPDATE rules SET threshold = $2, points = $3, enabled = $4, version = version + 1
             WHERE id = $1 AND version = $5",
        )
        .bind(&change.id)
        .bind(change.threshold)
        .bind(change.points)
        .bind(change.enabled)
        .bind(version)
        .execute(&self.pool)
        .await
        .map_err(UpdateError::Database)?;
        if updated.rows_affected() == 0 {
            return Err(UpdateError::Stale);
        }
        Ok(StoredRule {
            setting: change.clone(),
            version: version + 1,
        })
    }

    /// Replays recent snapshots with one rule changed. Nothing is written.
    pub async fn what_if(&self, change: &Setting) -> std::result::Result<WhatIf, UpdateError> {
        let current: Vec<Setting> = self
            .rules()
            .await
            .map_err(UpdateError::Database)?
            .into_iter()
            .map(|r| r.setting)
            .collect();
        if !current.iter().any(|s| s.id == change.id) {
            return Err(UpdateError::UnknownRule);
        }
        let proposed: Vec<Setting> = current
            .iter()
            .map(|s| {
                if s.id == change.id {
                    change.clone()
                } else {
                    s.clone()
                }
            })
            .collect();

        let rows = sqlx::query(
            "SELECT features, label FROM history WHERE features IS NOT NULL
             ORDER BY (label IS NOT NULL) DESC, at DESC LIMIT $1",
        )
        .bind(WHAT_IF_SAMPLE)
        .fetch_all(&self.pool)
        .await
        .map_err(UpdateError::Database)?;

        let mut result = WhatIf::default();
        for row in rows {
            let features: Json<Features> =
                row.try_get("features").map_err(UpdateError::Database)?;
            let label: Option<String> = row.try_get("label").map_err(UpdateError::Database)?;
            result.sample += 1;
            result.frauds_total += i32::from(label.as_deref() == Some("fraud"));
            result.current.count(
                rules::evaluate(&features.0, &current).action,
                label.as_deref(),
            );
            result.proposed.count(
                rules::evaluate(&features.0, &proposed).action,
                label.as_deref(),
            );
        }
        Ok(result)
    }

    /// Records what an analyst decided. Safe to repeat, because messages can arrive twice.
    pub async fn resolve(
        &self,
        payment_id: &str,
        card_token: &str,
        device_id: &str,
        fraud: bool,
    ) -> Result<()> {
        let mut tx = self.pool.begin().await?;
        sqlx::query("UPDATE history SET label = $2 WHERE payment_id = $1")
            .bind(payment_id)
            .bind(if fraud { "fraud" } else { "legitimate" })
            .execute(&mut *tx)
            .await?;
        if fraud {
            sqlx::query("INSERT INTO blocklist (kind, value) VALUES ('card', $1), ('device', $2) ON CONFLICT DO NOTHING")
                .bind(card_token)
                .bind(device_id)
                .execute(&mut *tx)
                .await?;
        }
        tx.commit().await
    }
}
