Captured on Linux with ps from procps-ng 4.0.4 using `ps -ww -p PID -o pid= -o stat= -o args=`.

The running host and unreaped exit helper are the host test binary; the unrelated process is the Python capture driver. PIDs, the temporary test-binary path and the temporary state directory are normalized. Parser tests derive malformed variants from these actual captures. Runtime tests also inspect real fixture processes on each CI OS.
