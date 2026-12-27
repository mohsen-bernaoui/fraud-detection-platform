//! Learns from analysts: consumes `case.resolved` so confirmed fraud is blocked from then on.

use crate::store::Store;
use crate::telemetry::Headers;
use futures_util::StreamExt;
use lapin::{
    Channel, Connection, ConnectionProperties, ExchangeKind,
    options::{
        BasicAckOptions, BasicConsumeOptions, BasicNackOptions, BasicQosOptions,
        ExchangeDeclareOptions, QueueBindOptions, QueueDeclareOptions,
    },
    types::{AMQPValue, FieldTable},
};
use opentelemetry::global;
use serde::Deserialize;
use std::time::Duration;
use tracing::Instrument;
use tracing_opentelemetry::OpenTelemetrySpanExt;

const EVENTS: &str = "fraud.events";
const DEAD_LETTERS: &str = "fraud.dlx";
const QUEUE: &str = "risk.case-resolved";
const ROUTING_KEY: &str = "case.resolved";

#[derive(Deserialize)]
struct CaseResolved {
    payment_id: String,
    card_token: String,
    device_id: String,
    verdict: String,
}

/// Data errors and constraint violations repeat for ever; anything else may pass.
fn hopeless_code(sqlstate: Option<&str>) -> bool {
    sqlstate.is_some_and(|code| code.starts_with("22") || code.starts_with("23"))
}

/// Consumes for ever, reconnecting when the broker goes away.
pub async fn run(url: String, store: Store) {
    loop {
        if let Err(error) = consume(&url, &store).await {
            tracing::warn!(%error, "broker connection lost, retrying");
        }
        tokio::time::sleep(Duration::from_secs(2)).await;
    }
}

/// The same topology the Go services declare; the arguments have to match exactly.
async fn declare(channel: &Channel) -> lapin::Result<()> {
    let durable = ExchangeDeclareOptions {
        durable: true,
        ..Default::default()
    };
    for exchange in [EVENTS, DEAD_LETTERS] {
        channel
            .exchange_declare(
                exchange.into(),
                ExchangeKind::Topic,
                durable,
                FieldTable::default(),
            )
            .await?;
    }
    let mut arguments = FieldTable::default();
    arguments.insert(
        "x-queue-type".into(),
        AMQPValue::LongString("quorum".into()),
    );
    arguments.insert(
        "x-dead-letter-exchange".into(),
        AMQPValue::LongString(DEAD_LETTERS.into()),
    );
    arguments.insert("x-delivery-limit".into(), AMQPValue::LongInt(5));
    channel
        .queue_declare(QUEUE.into(), QueueDeclareOptions::durable(), arguments)
        .await?;

    let dead = format!("{QUEUE}.dead");
    channel
        .queue_declare(
            dead.as_str().into(),
            QueueDeclareOptions::durable(),
            FieldTable::default(),
        )
        .await?;
    for (queue, exchange) in [(QUEUE, EVENTS), (dead.as_str(), DEAD_LETTERS)] {
        channel
            .queue_bind(
                queue.into(),
                exchange.into(),
                ROUTING_KEY.into(),
                QueueBindOptions::default(),
                FieldTable::default(),
            )
            .await?;
    }
    Ok(())
}

async fn consume(url: &str, store: &Store) -> lapin::Result<()> {
    let connection = Connection::connect(url, ConnectionProperties::default()).await?;
    let channel = connection.create_channel().await?;
    declare(&channel).await?;
    channel.basic_qos(10, BasicQosOptions::default()).await?;
    let mut deliveries = channel
        .basic_consume(
            QUEUE.into(),
            "risk-engine".into(),
            BasicConsumeOptions::default(),
            FieldTable::default(),
        )
        .await?;

    while let Some(delivery) = deliveries.next().await {
        let delivery = delivery?;
        let refuse = |requeue| BasicNackOptions {
            requeue,
            ..Default::default()
        };
        let Ok(event) = serde_json::from_slice::<CaseResolved>(&delivery.data) else {
            tracing::error!("unreadable case.resolved message, dead-lettered");
            delivery.nack(refuse(false)).await?;
            continue;
        };
        let fraud = event.verdict == "fraud";
        let span = tracing::info_span!("process case.resolved", otel.kind = "consumer");
        let headers = Headers(delivery.properties.headers().as_ref());
        let _ = span.set_parent(global::get_text_map_propagator(|p| p.extract(&headers)));
        let recorded = store
            .resolve(
                &event.payment_id,
                &event.card_token,
                &event.device_id,
                fraud,
            )
            .instrument(span)
            .await;
        match recorded {
            Ok(()) => {
                delivery.ack(BasicAckOptions::default()).await?;
            }
            Err(error)
                if hopeless_code(error.as_database_error().and_then(|e| e.code()).as_deref()) =>
            {
                tracing::error!(%error, "the database refuses this verdict, dead-lettered");
                delivery.nack(refuse(false)).await?;
            }
            Err(error) => {
                // An outage. RabbitMQ does not count this against the delivery limit, so the
                // verdict waits until the database is back.
                tracing::warn!(%error, "could not record a verdict, will retry");
                tokio::time::sleep(Duration::from_secs(1)).await;
                delivery.nack(refuse(true)).await?;
            }
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::hopeless_code;

    #[test]
    fn only_bad_data_is_given_up_on() {
        assert!(hopeless_code(Some("22021")) && hopeless_code(Some("23514")));
        // Shutting down, serialization failure, and no answer at all.
        assert!(
            !hopeless_code(Some("57P01")) && !hopeless_code(Some("40001")) && !hopeless_code(None)
        );
    }
}
