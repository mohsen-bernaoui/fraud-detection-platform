pub mod consumer;
pub mod history;
pub mod model;
pub mod rules;
pub mod service;
pub mod store;
pub mod telemetry;

/// Generated from proto/risk/v1/risk.proto.
pub mod pb {
    tonic::include_proto!("risk.v1");
}
