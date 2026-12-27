-- One database and one login per service, so no service can read another's tables.
-- These passwords are for a local demo; the database is not published outside the network.
CREATE ROLE payments LOGIN PASSWORD 'payments_local';
CREATE ROLE risk LOGIN PASSWORD 'risk_local';
CREATE ROLE cases LOGIN PASSWORD 'cases_local';
CREATE DATABASE payments OWNER payments;
CREATE DATABASE risk OWNER risk;
CREATE DATABASE cases OWNER cases;
REVOKE CONNECT ON DATABASE payments FROM PUBLIC;
REVOKE CONNECT ON DATABASE risk FROM PUBLIC;
REVOKE CONNECT ON DATABASE cases FROM PUBLIC;
