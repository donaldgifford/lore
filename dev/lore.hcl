# lore.hcl for the local stack (`just dev-up`). Secret files live under
# dev/secrets/, which is not committed. See dev/README.md.

app "home" {
  app_id    = 6190074
  client_id = "Iv23liPnwIcEHpSuPN9g"

  private_key_file    = "dev/secrets/app/private-key.pem"
  client_secret_file  = "dev/secrets/app/client-secret"
  webhook_secret_file = "dev/secrets/app/webhook-secret"
}

scope "donaldgifford" {
  app      = "home"
  include  = ["*"]
  archived = false
  forks    = false
}

sync {
  backfill_since = "2026-01-01"
}

store {
  migrator_dsn_file = "dev/secrets/store/migrator-dsn"
  writer_dsn_file   = "dev/secrets/store/writer-dsn"
  api_dsn_file      = "dev/secrets/store/api-dsn"
}

admins {
  logins = ["donaldgifford"]
}

# A key file stands in for OpenBao here. `just dev-migrate` writes it.
tokens {
  key_file = "dev/secrets/tokens/key"
}

# The Meilisearch of `just dev-up`. Both roles hold its master key here;
# `just dev-migrate` writes it.
search {
  url             = "http://127.0.0.1:7700"
  search_key_file = "dev/secrets/search/master-key"
  index_key_file  = "dev/secrets/search/master-key"
}
