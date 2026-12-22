-- Executed once on a new Postgres volume. The app never needs the cluster admin login.
\getenv still_password STILL_DB_PASSWORD
CREATE ROLE still LOGIN PASSWORD :'still_password';
ALTER DATABASE still OWNER TO still;
