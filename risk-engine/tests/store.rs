//! Against a real YugabyteDB. Run with TEST_DATABASE_URL set and `cargo test -- --include-ignored`.

use futures_util::future::join_all;
use risk_engine::rules::{Action, Setting};
use risk_engine::store::{Payment, Store, UpdateError};
use std::sync::atomic::{AtomicU64, Ordering};
use time::OffsetDateTime;
use tokio::sync::Mutex;

const NEEDS_DB: &str = "set TEST_DATABASE_URL to run the database tests";

/// The tests share one database, and these two both move the count of known frauds.
static LABELS: Mutex<()> = Mutex::const_new(());

async fn store() -> Store {
    let url = std::env::var("TEST_DATABASE_URL").expect(NEEDS_DB);
    Store::connect(&url).await.expect("database")
}

/// Ids that no earlier run of these tests has used.
fn unique(prefix: &str) -> String {
    static NEXT: AtomicU64 = AtomicU64::new(0);
    let n = NEXT.fetch_add(1, Ordering::Relaxed);
    format!(
        "{prefix}-{}-{n}",
        OffsetDateTime::now_utc().unix_timestamp_nanos()
    )
}

fn payment(card: &str, device: &str) -> Payment {
    Payment {
        id: unique("pay"),
        card_token: card.into(),
        device_id: device.into(),
        category: "groceries".into(),
        country: "TN".into(),
        amount_cents: 2_000,
        at: OffsetDateTime::now_utc(),
    }
}

fn flagged_for<'a>(
    rule: &str,
    verdicts: impl Iterator<Item = &'a risk_engine::rules::Verdict>,
) -> usize {
    verdicts
        .filter(|v| v.reasons.iter().any(|r| r.rule == rule))
        .count()
}

#[tokio::test]
#[ignore = "needs a database"]
async fn a_burst_on_one_card_is_counted_even_when_it_arrives_at_once() {
    let store = store().await;
    let (card, device) = (unique("card"), unique("dev"));
    let burst: Vec<Payment> = (0..20).map(|_| payment(&card, &device)).collect();
    let verdicts = join_all(burst.iter().map(|p| store.score(p))).await;
    let verdicts: Vec<_> = verdicts.into_iter().map(|v| v.expect("scored")).collect();
    // Threshold 5: only the first four to commit can be below it.
    assert!(
        flagged_for("velocity", verdicts.iter()) >= 16,
        "velocity fired too rarely"
    );
}

#[tokio::test]
#[ignore = "needs a database"]
async fn a_retry_gets_the_first_answer_and_is_not_counted_twice() {
    let store = store().await;
    let (card, device) = (unique("card"), unique("dev"));
    let first = payment(&card, &device);
    let original = store.score(&first).await.expect("scored");
    for _ in 0..6 {
        assert_eq!(store.score(&first).await.expect("scored"), original);
    }
    let next = store.score(&payment(&card, &device)).await.expect("scored");
    assert_eq!(
        next.action,
        Action::Approve,
        "six retries must not look like six payments"
    );
}

#[tokio::test]
#[ignore = "needs a database"]
async fn a_confirmed_fraud_blocks_the_card_and_the_device() {
    let _labels = LABELS.lock().await;
    let store = store().await;
    let (card, device) = (unique("card"), unique("dev"));
    let first = payment(&card, &device);
    store.score(&first).await.expect("scored");
    store
        .resolve(&first.id, &card, &device, true)
        .await
        .expect("resolved");
    store
        .resolve(&first.id, &card, &device, true)
        .await
        .expect("a second delivery is harmless");

    let same_card = store
        .score(&payment(&card, &unique("dev")))
        .await
        .expect("scored");
    let same_device = store
        .score(&payment(&unique("card"), &device))
        .await
        .expect("scored");
    assert_eq!(
        (same_card.action, same_device.action),
        (Action::Decline, Action::Decline)
    );
}

#[tokio::test]
#[ignore = "needs a database"]
async fn a_stale_rule_edit_is_refused_and_what_if_changes_nothing() {
    let store = store().await;
    let rule = store
        .rules()
        .await
        .expect("rules")
        .into_iter()
        .find(|r| r.setting.id == "risky_category")
        .expect("seeded");
    let off = Setting {
        enabled: false,
        ..rule.setting.clone()
    };

    let preview = store.what_if(&off).await.expect("what if");
    assert_eq!(
        preview.current.approved + preview.current.held + preview.current.declined,
        preview.sample
    );
    let unchanged = store
        .rules()
        .await
        .expect("rules")
        .into_iter()
        .find(|r| r.setting.id == "risky_category")
        .expect("seeded");
    assert_eq!(
        (unchanged.version, unchanged.setting.enabled),
        (rule.version, rule.setting.enabled)
    );

    store
        .update_rule(&rule.setting, rule.version)
        .await
        .expect("first writer");
    let second = store.update_rule(&off, rule.version).await;
    assert!(matches!(second, Err(UpdateError::Stale)));
}

#[tokio::test]
#[ignore = "needs a database"]
async fn demo_history_is_added_once_and_gives_a_what_if_something_to_measure() {
    let _labels = LABELS.lock().await;
    let store = store().await;
    store.seed_demo().await.expect("seeded");
    let rule = store
        .rules()
        .await
        .expect("rules")
        .into_iter()
        .find(|r| r.setting.id == "velocity")
        .expect("seeded");
    let strict = Setting {
        threshold: 3,
        ..rule.setting
    };
    let first = store.what_if(&strict).await.expect("what if");
    store.seed_demo().await.expect("seeding twice is harmless");
    let again = store.what_if(&strict).await.expect("what if");
    assert!(
        first.frauds_total >= 90,
        "{} known frauds",
        first.frauds_total
    );
    assert_eq!(first.frauds_total, again.frauds_total);
    assert!(first.proposed.frauds_caught > first.current.frauds_caught);
    assert!(first.proposed.honest_flagged > first.current.honest_flagged);
}

#[tokio::test]
#[ignore = "needs a database"]
async fn warming_up_leaves_no_payments_behind() {
    let store = store().await;
    store.warm_up().await.expect("warm-up");
    let url = std::env::var("TEST_DATABASE_URL").expect(NEEDS_DB);
    let pool = sqlx::PgPool::connect(&url).await.expect("connect");
    let left: i64 =
        sqlx::query_scalar("SELECT count(*) FROM history WHERE payment_id LIKE 'warm-up-%'")
            .fetch_one(&pool)
            .await
            .expect("count");
    assert_eq!(left, 0);
}

#[tokio::test]
#[ignore = "needs a database"]
async fn a_burst_opens_no_new_connections() {
    let store = store().await;
    store.warm_up().await.expect("warm-up");
    let before = store.connections();
    let burst: Vec<Payment> = (0..20).map(|_| payment("steady", "steady")).collect();
    for verdict in join_all(burst.iter().map(|p| store.score(p))).await {
        verdict.expect("scored");
    }
    // A new connection is too slow to open while a payment waits.
    assert_eq!(store.connections(), before);
}

#[tokio::test]
#[ignore = "needs a database"]
async fn an_interrupted_migration_is_finished_on_the_next_start() {
    store().await;
    let url = std::env::var("TEST_DATABASE_URL").expect(NEEDS_DB);
    let pool = sqlx::PgPool::connect(&url).await.expect("connect");
    // YugabyteDB keeps tables made by a transaction that rolled back, so a migration can stop
    // with its tables there and nothing recorded.
    sqlx::query("DELETE FROM _sqlx_migrations")
        .execute(&pool)
        .await
        .expect("forget the migration");
    Store::connect(&url).await.expect("starts again");
}
