use risk_engine::{
    consumer, pb::risk_engine_server::RiskEngineServer, service::Engine, store::Store, telemetry,
};
use std::time::Duration;
use tonic::transport::Server;

fn setting(name: &str, default: &str) -> String {
    std::env::var(name).unwrap_or_else(|_| default.into())
}

/// The database starts slower than the engine, so keep trying for two minutes.
async fn connect(url: &str) -> Result<Store, sqlx::Error> {
    let mut attempts = 0;
    loop {
        match Store::connect(url).await {
            Ok(store) => return Ok(store),
            Err(error) if attempts < 60 => {
                attempts += 1;
                tracing::warn!(%error, "database not ready");
                tokio::time::sleep(Duration::from_secs(2)).await;
            }
            Err(error) => return Err(error),
        }
    }
}

async fn stop_requested() {
    let interrupt = tokio::signal::ctrl_c();
    #[cfg(unix)]
    {
        let terminate = tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate());
        let Ok(mut terminate) = terminate else {
            let _ = interrupt.await;
            return;
        };
        tokio::select! {
            _ = interrupt => {}
            _ = terminate.recv() => {}
        }
    }
    #[cfg(not(unix))]
    let _ = interrupt.await;
}

/// `risk-engine health`, for Docker: the image has no shell to check with. The port opens only
/// once the database is ready and seeded.
async fn healthy(address: std::net::SocketAddr) -> bool {
    let local = (std::net::Ipv4Addr::LOCALHOST, address.port());
    tokio::net::TcpStream::connect(local).await.is_ok()
}

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let address: std::net::SocketAddr = setting("GRPC_ADDR", "0.0.0.0:50051").parse()?;
    if std::env::args().nth(1).as_deref() == Some("health") {
        std::process::exit(i32::from(!healthy(address).await));
    }
    let traces = telemetry::init();
    let database = std::env::var("DATABASE_URL").map_err(|_| "DATABASE_URL is not set")?;
    let store = connect(&database).await?;
    if setting("SEED_DEMO", "false") == "true" {
        store.seed_demo().await?;
    }
    // Worth waiting for, not worth dying for: without it only the first payments are slow.
    for attempt in 1..=3 {
        match store.warm_up().await {
            Ok(()) => break,
            Err(error) => tracing::warn!(%error, attempt, "warm-up failed"),
        }
    }
    if let Ok(broker) = std::env::var("AMQP_URL") {
        tokio::spawn(consumer::run(broker, store.clone()));
    }

    let (health, health_service) = tonic_health::server::health_reporter();
    health.set_serving::<RiskEngineServer<Engine>>().await;
    tracing::info!(%address, "risk engine listening");
    Server::builder()
        .add_service(health_service)
        .add_service(RiskEngineServer::new(Engine { store }))
        .serve_with_shutdown(address, stop_requested())
        .await?;

    if let Some(traces) = traces {
        let _ = traces.shutdown();
    }
    Ok(())
}
