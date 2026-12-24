#!/bin/bash

[[ -z "${BBOX_EXPORTER_BOX_PASSWORD}" ]] && echo "Define password before launching this shell with\nexport BBOX_EXPORTER_BOX_PASSWORD='REDACTED'" && exit 1
[[ -z "${BBOX_EXPORTER_BOX_URL}" ]] && export BBOX_EXPORTER_BOX_URL="https://mabbox.bytel.fr"
[[ -z "${BBOX_EXPORTER_BOX_MANUFACTURER}" ]] && export BBOX_EXPORTER_BOX_MANUFACTURER="sagem"
[[ -z "${BBOX_EXPORTER_BOX_MODEL}" ]] && export BBOX_EXPORTER_BOX_MODEL="F5688b"
[[ -z "${BBOX_EXPORTER_BOX_FIRMWARE}" ]] && export BBOX_EXPORTER_BOX_FIRMWARE="25.1.22"
BASE_URL="${BBOX_EXPORTER_BOX_URL}/api/v1/"
DESTINATION="${BBOX_EXPORTER_BOX_MANUFACTURER}/${BBOX_EXPORTER_BOX_MODEL}/${BBOX_EXPORTER_BOX_FIRMWARE}/"
TMP=/tmp/$0.$$

echo "Extracting JSON responses for BBOX [${BASE_URL}], manufacturer [${BBOX_EXPORTER_BOX_MANUFACTURER}], model [${BBOX_EXPORTER_BOX_MODEL}], firmware [${BBOX_EXPORTER_BOX_FIRMWARE}]"

mkdir -p "${DESTINATION}"
jar="$(mktemp)" && trap 'rm -f "$jar"' EXIT && \
  curl -kfsS -c "$jar" --data-urlencode "password=${BBOX_EXPORTER_BOX_PASSWORD}" --data 'remember=1' "${BBOX_EXPORTER_BOX_URL}/api/v1/login" >/dev/null

for ENDPOINT in device iptv iptv/diags wan/ip wan/ip/stats wan/ftth/stats wan/diags lan/stats device/cpu device/mem services hosts wireless wireless/24 wireless/5 wireless/6 wireless/7 wireless/24/stats wireless/5/stats wireless/6/stats wireless/7/stats dns/stats ; do
  TARGET="${DESTINATION}"$(echo "$ENDPOINT" | sed 's&/&-&g')".json"
  echo "Extracting response for endpoint [$ENDPOINT] under [$TARGET]"
  curl -kfsS -b "$jar" "${BBOX_EXPORTER_BOX_URL}/api/v1/${ENDPOINT}" > "${TMP}"
  if [[ "$?" -eq 0 ]] ; then
    cat "${TMP}" | jq > "${TARGET}"
  else
    echo "  > Error while processing this endpoint"
  fi
done

rm -f "${TMP}" >/dev/null 2>&1