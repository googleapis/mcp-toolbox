#!/usr/bin/env bash
set -euo pipefail

REALM="${KRB5_REALM:-CORP.EXAMPLE.COM}"
DOMAIN_LOWER="corp.example.com"
DC_HOST="${AD_DC_HOST:-dc1.corp.example.com}"
ADMIN_PASS="${AD_ADMIN_PASS:-Str0ngAdminPass!}"
SA_PASS="${MSSQL_SA_PASSWORD:-MssqlTestPass123!}"
SVC_LOGIN="${AD_SVC_LOGIN:-CORP\\svc_mcp_reader}"
TEST_DB="${MSSQL_TEST_DB:-test_database}"
KEYTAB_PATH="/var/opt/mssql/secrets/mssql.keytab"
SQLCMD="/opt/mssql-tools18/bin/sqlcmd"

if [ ! -f "$KEYTAB_PATH" ]; then
  echo "ERROR: $KEYTAB_PATH must be provided before starting" >&2
  exit 1
fi

chown mssql:mssql "$KEYTAB_PATH"
chmod 600 "$KEYTAB_PATH"

# Wait for Samba AD DC KDC + LDAP ports
for i in $(seq 1 60); do
  if (echo >/dev/tcp/"${DC_HOST}"/88) >/dev/null 2>&1 && (echo >/dev/tcp/"${DC_HOST}"/389) >/dev/null 2>&1; then
    break
  fi
  sleep 1
done

cat >/etc/krb5.conf <<EOF
[libdefaults]
  default_realm = ${REALM}
  dns_lookup_realm = false
  dns_lookup_kdc = false
  udp_preference_limit = 1
  rdns = false

[realms]
  ${REALM} = {
    kdc = ${DC_HOST}:88
    admin_server = ${DC_HOST}
  }

[domain_realm]
  .${DOMAIN_LOWER} = ${REALM}
  ${DOMAIN_LOWER} = ${REALM}
EOF

# Join AD domain to obtain computer keytab (/etc/krb5.keytab) for SSSD SID resolution
printf '%s' "${ADMIN_PASS}" | adcli join \
  --domain="${DOMAIN_LOWER}" \
  --domain-controller="${DC_HOST}" \
  --computer-name="SQL1" \
  --host-fqdn="sql1.${DOMAIN_LOWER}" \
  --login-user=Administrator \
  --stdin-password \
  --verbose

cat >/etc/sssd/sssd.conf <<EOF
[sssd]
services = nss
config_file_version = 2
domains = ${DOMAIN_LOWER}

[domain/${DOMAIN_LOWER}]
id_provider = ad
access_provider = ad
ad_domain = ${DOMAIN_LOWER}
ad_server = ${DC_HOST}
ad_hostname = sql1.${DOMAIN_LOWER}
krb5_realm = ${REALM}
use_fully_qualified_names = false
ldap_id_mapping = true
fallback_homedir = /home/%u
EOF

chmod 600 /etc/sssd/sssd.conf
sed -i 's/^passwd:.*/passwd:         files sss/' /etc/nsswitch.conf
sed -i 's/^group:.*/group:          files sss/' /etc/nsswitch.conf

# Start SSSD in foreground-style background daemon without systemd
sssd -i -d 3 &
SSSD_PID=$!

# Configure SQL Server Kerberos keytab
cat >/var/opt/mssql/mssql.conf <<EOF
[network]
kerberoskeytabfile = ${KEYTAB_PATH}
EOF
chown mssql:mssql /var/opt/mssql/mssql.conf

# Start SQL Server as mssql user
su -s /bin/bash mssql -c 'ACCEPT_EULA=Y MSSQL_SA_PASSWORD="'"${SA_PASS}"'" /opt/mssql/bin/sqlservr' &
SQL_PID=$!

trap 'kill "$SQL_PID" "$SSSD_PID" 2>/dev/null || true' EXIT TERM INT

# Wait for SQL Server readiness
for i in $(seq 1 60); do
  if "$SQLCMD" -S localhost -U sa -P "$SA_PASS" -C -Q "SELECT 1" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done

# Provision least-privilege Windows login, test database, and seed table
"$SQLCMD" -S localhost -U sa -P "$SA_PASS" -C -Q "
IF NOT EXISTS (SELECT 1 FROM sys.server_principals WHERE name = N'${SVC_LOGIN}')
  CREATE LOGIN [${SVC_LOGIN}] FROM WINDOWS;
GRANT VIEW SERVER STATE TO [${SVC_LOGIN}];
IF DB_ID(N'${TEST_DB}') IS NULL
  CREATE DATABASE [${TEST_DB}];
"

"$SQLCMD" -S localhost -d "${TEST_DB}" -U sa -P "$SA_PASS" -C -Q "
IF NOT EXISTS (SELECT 1 FROM sys.database_principals WHERE name = N'${SVC_LOGIN}')
  CREATE USER [${SVC_LOGIN}] FOR LOGIN [${SVC_LOGIN}];
ALTER ROLE [db_owner] ADD MEMBER [${SVC_LOGIN}];
"

echo "KERBEROS_MSSQL_READY"

wait "$SQL_PID"
