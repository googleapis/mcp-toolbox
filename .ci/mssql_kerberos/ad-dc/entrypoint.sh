#!/usr/bin/env bash
set -euo pipefail

REALM="${KRB5_REALM:-CORP.EXAMPLE.COM}"
DOMAIN="${AD_DOMAIN:-CORP}"
ADMIN_PASS="${AD_ADMIN_PASS:-Str0ngAdminPass!}"
SVC_USER="${AD_SVC_USER:-svc_mcp_reader}"
SVC_PASS="${AD_SVC_PASS:-McpReaderPass123!}"
SQL_HOST="${SQL_HOST:-sql1}"
SQL_FQDN="${SQL_FQDN:-sql1.corp.example.com}"
SQL_PORT="${SQL_PORT:-1433}"
ARTIFACTS_DIR="${ARTIFACTS_DIR:-/artifacts}"

mkdir -p "$ARTIFACTS_DIR"

if [ ! -f /var/lib/samba/private/sam.ldb ]; then
  rm -f /etc/samba/smb.conf
  rm -rf /var/lib/samba/* /var/cache/samba/*

  FWD_IP="$(awk '/^nameserver/ {print $2; exit}' /etc/resolv.conf || true)"
  FWD_OPT=""
  if [ -n "$FWD_IP" ] && [ "$FWD_IP" != "127.0.0.1" ]; then
    FWD_OPT="--option=dns forwarder = ${FWD_IP}"
  fi

  samba-tool domain provision \
    --server-role=dc \
    --use-rfc2307 \
    --dns-backend=SAMBA_INTERNAL \
    --realm="${REALM}" \
    --domain="${DOMAIN}" \
    --adminpass="${ADMIN_PASS}" \
    --host-name=dc1 \
    --option="xattr_tdb:file=/var/lib/samba/private/xattr.tdb" \
    --option="posix:eadb=/var/lib/samba/private/eadb.tdb" \
    ${FWD_OPT:+"$FWD_OPT"}

  cat >/etc/krb5.conf <<EOF
[libdefaults]
  default_realm = ${REALM}
  dns_lookup_realm = false
  dns_lookup_kdc = false
  udp_preference_limit = 1

[realms]
  ${REALM} = {
    kdc = 127.0.0.1:88
  }
EOF

  samba-tool domain passwordsettings set --complexity=off --min-pwd-length=6 --max-pwd-age=0 --min-pwd-age=0

  # Create AD service account for Toolbox and export client keytab
  samba-tool user create "${SVC_USER}" "${SVC_PASS}" \
    --use-username-as-cn \
    --given-name="MCP" \
    --surname="Reader"
  samba-tool user setexpiry "${SVC_USER}" --noexpiry

  samba-tool domain exportkeytab "${ARTIFACTS_DIR}/svc_mcp_reader.keytab" \
    --principal="${SVC_USER}@${REALM}"

  # Create SQL Server service account, register MSSQLSvc SPNs, and export mssql.keytab
  samba-tool user create sqlsvc "${ADMIN_PASS}" --use-username-as-cn
  samba-tool user setexpiry sqlsvc --noexpiry
  samba-tool spn add "MSSQLSvc/${SQL_FQDN}:${SQL_PORT}" sqlsvc
  samba-tool spn add "MSSQLSvc/${SQL_FQDN}" sqlsvc
  samba-tool spn add "MSSQLSvc/${SQL_HOST}:${SQL_PORT}" sqlsvc
  samba-tool spn add "MSSQLSvc/${SQL_HOST}" sqlsvc

  samba-tool domain exportkeytab "${ARTIFACTS_DIR}/mssql.keytab" \
    --principal="MSSQLSvc/${SQL_FQDN}:${SQL_PORT}"
  samba-tool domain exportkeytab "${ARTIFACTS_DIR}/mssql.keytab" \
    --principal="MSSQLSvc/${SQL_FQDN}"
  samba-tool domain exportkeytab "${ARTIFACTS_DIR}/mssql.keytab" \
    --principal="MSSQLSvc/${SQL_HOST}:${SQL_PORT}"
  samba-tool domain exportkeytab "${ARTIFACTS_DIR}/mssql.keytab" \
    --principal="MSSQLSvc/${SQL_HOST}"
  samba-tool domain exportkeytab "${ARTIFACTS_DIR}/mssql.keytab" \
    --principal="sqlsvc@${REALM}"

  chmod 644 "${ARTIFACTS_DIR}/mssql.keytab" "${ARTIFACTS_DIR}/svc_mcp_reader.keytab"
fi

samba -F --debug-stdout &
SAMBA_PID=$!
trap 'kill "$SAMBA_PID" 2>/dev/null || true' EXIT TERM INT

# Wait for KDC to mint a client credential cache for credCacheFile tests
for i in $(seq 1 30); do
  if KRB5CCNAME="${ARTIFACTS_DIR}/krb5cc_test" kinit -k -t "${ARTIFACTS_DIR}/svc_mcp_reader.keytab" "${SVC_USER}@${REALM}" 2>/dev/null; then
    break
  fi
  sleep 1
done
test -s "${ARTIFACTS_DIR}/krb5cc_test"
chmod 644 "${ARTIFACTS_DIR}/krb5cc_test"

echo "AD_DC_READY"
wait "$SAMBA_PID"
