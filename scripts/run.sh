#!/bin/sh
# Supervisor: restarts the engine right away if it dies, including after kill -9.
while true; do
  /app/tickwatch serve
  echo "tickwatch exited with status $?, restarting in 1s" >&2
  sleep 1
done
