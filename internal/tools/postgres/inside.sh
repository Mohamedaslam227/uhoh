# Runs in the pod, with the port as $1. It changes nothing and reads no password.

# Find the socket. CloudNativePG uses /controller/run, most others /var/run.
for dir in "${PGHOST:-}" /var/run/postgresql /controller/run /run/postgresql /tmp; do
  for socket in "$dir/.s.PGSQL.$1" "$dir"/.s.PGSQL.*[0-9]; do
    [ -S "$socket" ] && break 2
  done
  socket=
done
if [ -z "$socket" ]; then
  echo "there is no Postgres socket in this container" >&2
  exit 1
fi

# Find a program that can connect to it. Alpine has nc, Debian has perl.
if nc --help 2>&1 | grep -q BusyBox; then
  way=nc
elif command -v perl >/dev/null 2>&1; then
  way=perl
elif command -v python3 >/dev/null 2>&1; then
  way=python3
elif command -v socat >/dev/null 2>&1; then
  way=socat
else
  echo "this container has no program to reach the Postgres socket" >&2
  exit 1
fi

printf 'uhoh\t%s\t%s\t%s\n' "${POSTGRES_USER:-${POSTGRESQL_USERNAME:-}}" "${POSTGRES_DB:-${POSTGRESQL_DATABASE:-}}" "${socket##*.}"

case $way in
nc) exec nc "local:$socket" ;;
socat) exec socat - "UNIX-CONNECT:$socket" ;;
perl) exec perl -MIO::Socket::UNIX -e '
  my $server = IO::Socket::UNIX->new($ARGV[0]) or die "connect: $!\n";
  sub copy {
    my ($from, $to) = @_;
    while (sysread($from, my $data, 65536)) {
      my $done = 0;
      while ($done < length $data) {
        my $n = syswrite($to, $data, length($data) - $done, $done);
        return unless defined $n;
        $done += $n;
      }
    }
  }
  my $child = fork() // die "fork: $!\n";
  if (!$child) { copy(\*STDIN, $server); shutdown($server, 1); exit }
  copy($server, \*STDOUT);
  kill 15, $child;
' "$socket" ;;
python3) exec python3 -c '
import os, socket, sys, threading
server = socket.socket(socket.AF_UNIX)
server.connect(sys.argv[1])
def send():
    while data := os.read(0, 65536):
        server.sendall(data)
    server.shutdown(socket.SHUT_WR)
threading.Thread(target=send, daemon=True).start()
while data := server.recv(65536):
    while data:
        data = data[os.write(1, data):]
os._exit(0)
' "$socket" ;;
esac
