//! Logs always; traces too when OTEL_EXPORTER_OTLP_ENDPOINT points at a collector.

use lapin::types::{AMQPValue, FieldTable};
use opentelemetry::{global, propagation::Extractor, trace::TracerProvider};
use opentelemetry_otlp::WithExportConfig;
use opentelemetry_sdk::{Resource, propagation::TraceContextPropagator, trace::SdkTracerProvider};
use tracing_subscriber::{EnvFilter, layer::SubscriberExt, util::SubscriberInitExt};

pub fn init() -> Option<SdkTracerProvider> {
    global::set_text_map_propagator(TraceContextPropagator::new());
    let provider = std::env::var("OTEL_EXPORTER_OTLP_ENDPOINT")
        .ok()
        .and_then(|endpoint| {
            let exporter = opentelemetry_otlp::SpanExporter::builder()
                .with_tonic()
                .with_endpoint(endpoint)
                .build();
            match exporter {
                Ok(exporter) => Some(
                    SdkTracerProvider::builder()
                        .with_batch_exporter(exporter)
                        .with_resource(Resource::builder().with_service_name("risk-engine").build())
                        .build(),
                ),
                Err(error) => {
                    eprintln!("tracing disabled: {error}");
                    None
                }
            }
        });
    let spans = provider
        .as_ref()
        .map(|p| tracing_opentelemetry::layer().with_tracer(p.tracer("risk-engine")));
    tracing_subscriber::registry()
        .with(EnvFilter::try_from_default_env().unwrap_or_else(|_| "info".into()))
        .with(tracing_subscriber::fmt::layer())
        .with(spans)
        .init();
    provider
}

/// Reads the caller's trace context from gRPC metadata.
pub struct Metadata<'a>(pub &'a tonic::metadata::MetadataMap);

impl Extractor for Metadata<'_> {
    fn get(&self, key: &str) -> Option<&str> {
        self.0.get(key).and_then(|value| value.to_str().ok())
    }

    fn keys(&self) -> Vec<&str> {
        self.0
            .keys()
            .filter_map(|key| match key {
                tonic::metadata::KeyRef::Ascii(key) => Some(key.as_str()),
                tonic::metadata::KeyRef::Binary(_) => None,
            })
            .collect()
    }
}

/// Reads the trace context a message carried.
pub struct Headers<'a>(pub Option<&'a FieldTable>);

impl Extractor for Headers<'_> {
    fn get(&self, key: &str) -> Option<&str> {
        let (_, value) = self.0?.inner().iter().find(|(k, _)| k.as_str() == key)?;
        match value {
            AMQPValue::LongString(text) => std::str::from_utf8(text.as_bytes()).ok(),
            _ => None,
        }
    }

    fn keys(&self) -> Vec<&str> {
        self.0
            .map(|table| table.inner().keys().map(|k| k.as_str()).collect())
            .unwrap_or_default()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use opentelemetry::{propagation::TextMapPropagator, trace::TraceContextExt};

    #[test]
    fn a_message_carries_its_trace_to_the_consumer() {
        let id = "0af7651916cd43dd8448eb211c80319c";
        let mut table = FieldTable::default();
        table.insert(
            "traceparent".into(),
            AMQPValue::LongString(format!("00-{id}-b7ad6b7169203331-01").into()),
        );
        let context = TraceContextPropagator::new().extract(&Headers(Some(&table)));
        assert_eq!(context.span().span_context().trace_id().to_string(), id);
        let none = TraceContextPropagator::new().extract(&Headers(None));
        assert!(!none.span().span_context().is_valid());
    }
}
