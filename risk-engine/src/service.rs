//! The gRPC face of the engine: check the input, call the store, translate the errors.

use crate::pb::{self, risk_engine_server::RiskEngine};
use crate::rules::{Action, DEFINITIONS, Setting, Verdict};
use crate::store::{Outcome, Payment, Store, StoredRule, UpdateError};
use crate::telemetry::Metadata;
use opentelemetry::global;
use time::OffsetDateTime;
use tonic::{Request, Response, Status};
use tracing::Instrument;
use tracing_opentelemetry::OpenTelemetrySpanExt;

pub struct Engine {
    pub store: Store,
}

fn database(error: sqlx::Error) -> Status {
    tracing::error!(%error, "database error");
    Status::unavailable("database unavailable")
}

fn refused(error: UpdateError) -> Status {
    match error {
        UpdateError::UnknownRule => Status::not_found("unknown rule"),
        UpdateError::Stale => Status::aborted("the rule changed since it was read"),
        UpdateError::Database(error) => database(error),
    }
}

/// Text that arrives from outside: present, short, and without NUL, which the database refuses.
fn text(value: String, field: &str) -> Result<String, Status> {
    if value.is_empty() || value.len() > 128 || value.contains('\0') {
        return Err(Status::invalid_argument(format!(
            "{field} is missing or not valid"
        )));
    }
    Ok(value)
}

fn setting(id: String, threshold: i64, points: i32, enabled: bool) -> Result<Setting, Status> {
    if !(1..=1_000_000).contains(&threshold) {
        return Err(Status::invalid_argument(
            "threshold must be between 1 and 1000000",
        ));
    }
    if !(0..=100).contains(&points) {
        return Err(Status::invalid_argument("points must be between 0 and 100"));
    }
    Ok(Setting {
        id: text(id, "rule")?,
        threshold,
        points,
        enabled,
    })
}

fn payment(request: pb::ScoreRequest) -> Result<Payment, Status> {
    let at = request
        .at
        .and_then(|t| {
            let nanos = i128::from(t.seconds) * 1_000_000_000 + i128::from(t.nanos);
            OffsetDateTime::from_unix_timestamp_nanos(nanos).ok()
        })
        .ok_or_else(|| Status::invalid_argument("at is missing or not valid"))?;
    if !(1..=100_000_000).contains(&request.amount_cents) {
        return Err(Status::invalid_argument(
            "amount_cents must be between 1 and 100000000",
        ));
    }
    if request.country.len() != 2 || !request.country.bytes().all(|b| b.is_ascii_uppercase()) {
        return Err(Status::invalid_argument(
            "country must be two capital letters",
        ));
    }
    Ok(Payment {
        id: text(request.payment_id, "payment_id")?,
        card_token: text(request.card_token, "card_token")?,
        device_id: text(request.device_id, "device_id")?,
        category: text(request.merchant_category, "merchant_category")?,
        country: request.country,
        amount_cents: request.amount_cents,
        at,
    })
}

fn response(verdict: Verdict) -> pb::ScoreResponse {
    let action = match verdict.action {
        Action::Approve => pb::Action::Approve,
        Action::Review => pb::Action::Review,
        Action::Decline => pb::Action::Decline,
    };
    pb::ScoreResponse {
        action: action.into(),
        score: verdict.score,
        model_risk: Some(verdict.model_risk),
        reasons: verdict
            .reasons
            .into_iter()
            .map(|r| pb::Reason {
                rule: r.rule,
                detail: r.detail,
                points: r.points,
            })
            .collect(),
    }
}

fn rule(stored: StoredRule) -> pb::Rule {
    let definition = DEFINITIONS.iter().find(|d| d.id == stored.setting.id);
    pb::Rule {
        id: stored.setting.id,
        name: definition.map(|d| d.name).unwrap_or_default().into(),
        description: definition.map(|d| d.description).unwrap_or_default().into(),
        threshold_label: definition
            .map(|d| d.threshold_label)
            .unwrap_or_default()
            .into(),
        threshold: stored.setting.threshold,
        points: stored.setting.points,
        enabled: stored.setting.enabled,
        version: stored.version,
    }
}

fn outcome(o: Outcome) -> pb::Outcome {
    pb::Outcome {
        approved: o.approved,
        held: o.held,
        declined: o.declined,
        frauds_caught: o.frauds_caught,
        honest_flagged: o.honest_flagged,
    }
}

#[tonic::async_trait]
impl RiskEngine for Engine {
    async fn score(
        &self,
        request: Request<pb::ScoreRequest>,
    ) -> Result<Response<pb::ScoreResponse>, Status> {
        let parent = global::get_text_map_propagator(|p| p.extract(&Metadata(request.metadata())));
        let span = tracing::info_span!("risk.v1.RiskEngine/Score", otel.kind = "server");
        // Fails only when tracing is off, which needs no action.
        let _ = span.set_parent(parent);
        async {
            let payment = payment(request.into_inner())?;
            let verdict = self.store.score(&payment).await.map_err(database)?;
            tracing::info!(payment = %payment.id, score = verdict.score, action = ?verdict.action, "scored");
            Ok(Response::new(response(verdict)))
        }
        .instrument(span)
        .await
    }

    async fn list_rules(
        &self,
        _: Request<pb::ListRulesRequest>,
    ) -> Result<Response<pb::ListRulesResponse>, Status> {
        let rules = self.store.rules().await.map_err(database)?;
        Ok(Response::new(pb::ListRulesResponse {
            rules: rules.into_iter().map(rule).collect(),
        }))
    }

    async fn update_rule(
        &self,
        request: Request<pb::UpdateRuleRequest>,
    ) -> Result<Response<pb::Rule>, Status> {
        let r = request.into_inner();
        let change = setting(r.id, r.threshold, r.points, r.enabled)?;
        let stored = self
            .store
            .update_rule(&change, r.version)
            .await
            .map_err(refused)?;
        Ok(Response::new(rule(stored)))
    }

    async fn what_if(
        &self,
        request: Request<pb::WhatIfRequest>,
    ) -> Result<Response<pb::WhatIfResponse>, Status> {
        let r = request.into_inner();
        let change = setting(r.id, r.threshold, r.points, r.enabled)?;
        let result = self.store.what_if(&change).await.map_err(refused)?;
        Ok(Response::new(pb::WhatIfResponse {
            sample: result.sample,
            frauds_total: result.frauds_total,
            current: Some(outcome(result.current)),
            proposed: Some(outcome(result.proposed)),
        }))
    }
}
