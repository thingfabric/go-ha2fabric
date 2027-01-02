#!/usr/bin/with-contenv bashio
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-ha2fabric Authors.
#
# Home Assistant add-on entrypoint for go-ha2fabric: maps the add-on options
# (bashio asks the Supervisor's API for them) onto the daemon's environment and
# exec's the daemon in its own process. s6-overlay's /init stays PID 1;
# S6_CMD_RECEIVE_SIGNALS=1 (addon/Dockerfile) hands it the container's
# SIGTERM, and the add-on ends when the daemon exits.
# SUPERVISOR_SOCKET, and SUPERVISOR_TOKEN while the Supervisor still
# injects it, are already in the environment (with-contenv); the daemon
# reaches the Supervisor over the socket when it exists, else with the
# token over TCP (ws://supervisor/core/websocket), and never logs or stores
# the token.
#
# A value is assigned first and exported after: set -e does not see a command
# substitution fail inside an export.
set -e

# Called by the loop below: one question, whose answer bashio keeps in its
# cache for the options that follow.
if [ "${1:-}" = ask ]; then
  bashio::config 'port' >/dev/null
  exit 0
fi

bashio::log.info "Starting go-ha2fabric add-on..."

# A Supervisor that restarts beside the add-on refuses the question or never
# answers it, and bashio's curl has no time limit: a process of its own, which
# timeout ends.
for try in 1 2 3 4 5 6 7 8 9 10; do
  if timeout 10 bashio "$0" ask; then break; fi
  if [ "${try}" = 10 ]; then
    bashio::exit.nok "The Supervisor does not answer, so the add-on's options cannot be read. Start the add-on again once the Supervisor runs."
  fi
  sleep 2
done

# --- The Matter node ---
LISTEN=":$(bashio::config 'port')"
export LISTEN
# Unset, the daemon draws a random passcode on the first start and keeps it
# in /data/passcode.json. Options saved before 0.7.0 keep the value they
# stored (the old default 20202021 gets a warning); options never saved
# have no passcode after the update.
if bashio::config.has_value 'passcode'; then
  PASSCODE="$(bashio::config 'passcode')"
  export PASSCODE
fi
DISCRIMINATOR="$(bashio::config 'discriminator')"
export DISCRIMINATOR
VENDOR_ID="$(bashio::config 'vendor_id')"
export VENDOR_ID
PRODUCT_ID="$(bashio::config 'product_id')"
export PRODUCT_ID
LABEL="$(bashio::config 'label')"
export LABEL
# The node's store (fabrics, credentials, endpoint numbers) on the add-on's
# persistent /data: losing it unpairs the bridge.
export STORE_PATH="/data/ha2fabric.db"
# The hot backup (#104, addon/config.yaml backup: hot): the hooks, and the
# image's health check, reach the daemon on this socket, inside the
# container. The Supervisor runs no pre-backup hook while the add-on is
# stopped, and the backup leaves the live stores out, so the daemon copies
# them to their snapshots at its stop; the next start removes them.
export BACKUP_SOCKET="/run/ha2fabric/backup.sock"
export SNAPSHOT_ON_STOP="true"

# --- Exposure ---
EXPOSE_ASSIST="$(bashio::config 'expose_assist')"
export EXPOSE_ASSIST
# Cameras are opt-in (docs/operations.md "Cameras (opt-in)").
CAMERA="$(bashio::config 'camera')"
export CAMERA
# Off, the web UI's pairing page opens the commissioning window; an
# installation from before the option has none, which is off.
if bashio::config.true 'window_while_unpaired'; then
  export WINDOW_WHILE_UNPAIRED="true"
fi
# Lists arrive one item per line; the daemon splits on newlines and commas
# (label names keep their spaces).
INCLUDE=""
if bashio::config.has_value 'include'; then
  INCLUDE="$(bashio::config 'include')"
fi
export INCLUDE
EXCLUDE=""
if bashio::config.has_value 'exclude'; then
  EXCLUDE="$(bashio::config 'exclude')"
fi
export EXCLUDE
INCLUDE_LABELS=""
if bashio::config.has_value 'include_labels'; then
  INCLUDE_LABELS="$(bashio::config 'include_labels')"
fi
export INCLUDE_LABELS
EXCLUDE_LABELS=""
if bashio::config.has_value 'exclude_labels'; then
  EXCLUDE_LABELS="$(bashio::config 'exclude_labels')"
fi
export EXCLUDE_LABELS

LOG_LEVEL="$(bashio::config 'log_level')"
export LOG_LEVEL
# An installation from before 0.6.0 may lack node_limit: the daemon's
# default (8) holds then.
if bashio::config.has_value 'node_limit'; then
  NODE_LIMIT="$(bashio::config 'node_limit')"
  export NODE_LIMIT
fi
# The mDNS responder's interfaces (docs/operations.md "mDNS"); empty, or an
# installation from before 0.6.0 without the option, is every interface.
MDNS_INTERFACES=""
if bashio::config.has_value 'mdns_interfaces'; then
  MDNS_INTERFACES="$(bashio::config 'mdns_interfaces')"
fi
export MDNS_INTERFACES

# Where the web UI files an issue about a diagnostic report; an empty
# option offers only the copy of the report's text.
if bashio::config.has_value 'issue_url'; then
  ISSUE_URL="$(bashio::config 'issue_url')"
  export ISSUE_URL
else
  export ISSUE_URL="off"
fi

# --- Web UI through Ingress ---
# On the host's network: listen on ingress_port and serve only the Ingress
# proxy (172.30.32.2); the daemon's administrator there is a Home Assistant
# administrator (docs/operations.md, The web UI). The daemon binds the
# unspecified host to the address the Supervisor gives the add-on (the
# Supervisor network's gateway, where the proxy connects); until it is read
# the web UI listens on 0.0.0.0, with a warning.
export WEB_LISTEN="0.0.0.0:8486"
export WEB_ALLOW="172.30.32.2"

bashio::log.info "Matter node on UDP ${LISTEN}, store ${STORE_PATH}; web UI through Ingress."

exec /usr/bin/ha2fabric
