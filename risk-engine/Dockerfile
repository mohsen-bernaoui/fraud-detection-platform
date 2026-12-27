# Built from the repository root, because the gRPC contract lives in proto/.
FROM rust:1.100-slim-trixie AS build
WORKDIR /src
COPY proto proto
COPY risk-engine/Cargo.toml risk-engine/Cargo.lock risk-engine/build.rs risk-engine/
COPY risk-engine/src risk-engine/src
COPY risk-engine/migrations risk-engine/migrations
WORKDIR /src/risk-engine
RUN cargo build --release --locked

FROM gcr.io/distroless/cc-debian13:nonroot
COPY --from=build /src/risk-engine/target/release/risk-engine /risk-engine
EXPOSE 50051
ENTRYPOINT ["/risk-engine"]
