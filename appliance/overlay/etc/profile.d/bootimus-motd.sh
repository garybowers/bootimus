if [ -r /etc/conf.d/bootimus ]; then
	set -a
	. /etc/conf.d/bootimus
	set +a
fi

case "$-" in
	*i*) [ -x /usr/local/bin/bootimus-info ] && /usr/local/bin/bootimus-info ;;
esac
