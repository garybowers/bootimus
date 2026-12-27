const IPXE_COLUMNS = 80;
const IPXE_LINES = 25;
const IPXE_MENU_ROW = 3;
const IPXE_MENU_ROWS = IPXE_LINES - 2 - IPXE_MENU_ROW;
const IPXE_STEP_LIMIT = 2000;
const IPXE_CHAIN_LIMIT = 16;

const IPXE_ERRORS = {
    EACCES: 'Permission denied',
    ECANCELED: 'Operation canceled',
    EINVAL: 'Invalid argument',
    EIO: 'Input/output error',
    ENOENT: 'No such file or directory',
    ENOEXEC: 'Exec format error',
    ENOTTY: 'Inappropriate I/O control operation',
    EPERM: 'Operation not permitted',
    ERANGE: 'Result too large',
    ESTATUS: 'Error 0x00000001',
    ETIMEDOUT: 'Connection timed out',
};

const IPXE_PAIRS = {
    default: [9, 9],
    normal: [7, 4],
    select: [7, 1],
    separator: [6, 4],
    edit: [0, 6],
    alert: [7, 1],
    url: [6, 4],
    pxe: [0, 7],
};
const IPXE_PAIR_NAMES = Object.keys(IPXE_PAIRS);
const IPXE_PALETTE = ['#000000', '#aa0000', '#00aa00', '#aa5500', '#0000aa', '#aa00aa', '#00aaaa', '#aaaaaa'];
const IPXE_BRIGHT = ['#555555', '#ff5555', '#55ff55', '#ffff55', '#5555ff', '#ff55ff', '#55ffff', '#ffffff'];

const IPXE_IMAGE_OPTIONS = { name: ['n', true], timeout: ['t', true], quiet: ['q', false], autofree: ['a', false], replace: ['r', false] };
const IPXE_SKIPPED_COMMANDS = new Set([
    'autoboot', 'certfree', 'certstat', 'certstore', 'config', 'cpuid', 'dhcp', 'fdt', 'fcels', 'fcstat', 'help', 'ibstat', 'ifclose', 'ifconf',
    'iflinkwait', 'ifopen', 'ifstat', 'imgdecrypt', 'imgextract', 'imgmem', 'imgset', 'imgstat', 'imgtrust', 'imgverify', 'ipstat',
    'iwlist', 'iwstat', 'lotest', 'md5sum', 'neighbour', 'nslookup', 'nstat', 'ntp', 'pciscan', 'ping', 'profstat', 'pxebs',
    'route', 'sha1sum', 'sha256sum', 'sha512sum', 'startpxe', 'stoppxe', 'sync', 'usbscan', 'vcreate', 'vdestroy',
]);
const IPXE_CLIENT_SETTINGS = new Set([
    'asset', 'board-serial', 'busid', 'busloc', 'bustype', 'chip', 'dhcp-server', 'dns', 'domain', 'filename', 'gateway', 'gateway6', 'hostname',
    'ifname', 'ip', 'ip6', 'linktype', 'mac', 'manufacturer', 'memsize', 'mtu', 'netmask', 'next-server', 'priority', 'product', 'root-path',
    'serial', 'skip-san-boot', 'syslog', 'unixtime', 'uuid', 'version', 'vendor-class', 'user-class',
]);

class IpxeOptionError extends Error {}

function ipxeTokens(line) {
    return line.split(/[ \t\n\v\f\r]+/).filter(Boolean);
}

function ipxeInteger(text) {
    if (/^0x[0-9a-f]+$/i.test(text)) return parseInt(text, 16);
    if (/^0[0-7]*$/.test(text)) return parseInt(text, 8);
    if (/^[0-9]+$/.test(text)) return parseInt(text, 10);
    throw new IpxeOptionError(`"${text}": invalid integer value`);
}

function ipxeKey(text) {
    return text.length === 1 ? text.charCodeAt(0) : ipxeInteger(text);
}

function ipxeOptions(argv, spec, min = 0, max = Infinity) {
    const options = {};
    let index = 1;
    const argument = name => {
        if (index >= argv.length || argv[index].startsWith('-')) throw new IpxeOptionError(`Option "${name}" requires an argument`);
        return argv[index++];
    };
    while (index < argv.length && argv[index].startsWith('-')) {
        const word = argv[index];
        if (word === '--') {
            index++;
            break;
        }
        if (word.startsWith('--')) {
            const [name, ...rest] = word.slice(2).split('=');
            const option = spec[name];
            if (!Object.hasOwn(spec, name)) throw new IpxeOptionError(`Unrecognised option "${word}"`);
            index++;
            if (!option[1] && rest.length) throw new IpxeOptionError(`Option "${name}" takes no argument`);
            options[name] = option[1] ? (rest.length ? rest.join('=') : argument(name)) : true;
            continue;
        }
        index++;
        for (let position = 1; position < Math.max(word.length, 2); position++) {
            const letter = word[position];
            const name = Object.keys(spec).find(key => spec[key][0] === letter);
            if (!name) throw new IpxeOptionError(`Unrecognised option "-${letter || ''}"`);
            if (!spec[name][1]) {
                options[name] = true;
                continue;
            }
            options[name] = position + 1 < word.length ? word.slice(position + 1) : argument(letter);
            break;
        }
    }
    const rest = argv.slice(index);
    if (rest.length < min || rest.length > max) throw new IpxeOptionError(`Usage: ${argv[0]}`);
    return { options, rest };
}

function ipxeParse(text) {
    const lines = [];
    let pending = '';
    const source = text.split('\n');
    if (source[source.length - 1] === '') source.pop();
    for (const raw of source) {
        let line = pending + raw.replace(/\r$/, '');
        if (line.endsWith('\\')) {
            pending = line.slice(0, -1);
            continue;
        }
        pending = '';
        line = line.replace(/^[ \t\v\f\r]+/, '');
        const match = line.match(/^:(\S*)\s?(.*)$/);
        lines.push(match ? { label: match[1], command: match[2] } : { label: null, command: line });
    }
    return lines;
}

function ipxeStatusError(status) {
    if (status === 401) return 'EACCES';
    if (status === 403) return 'EPERM';
    if (status === 404) return 'ENOENT';
    return 'EIO';
}

class IpxeTerminal {
    constructor() {
        this.clear();
    }

    clear() {
        this.rows = [''];
    }

    write(text) {
        for (const character of text) {
            const last = this.rows.length - 1;
            if (character === '\n') {
                this.rows.push('');
            } else if (character === '\b') {
                this.rows[last] = this.rows[last].slice(0, -1);
            } else {
                if (this.rows[last].length >= IPXE_COLUMNS) this.rows.push('');
                this.rows[this.rows.length - 1] += character < ' ' ? ' ' : character;
            }
        }
        if (this.rows.length > IPXE_LINES) this.rows.splice(0, this.rows.length - IPXE_LINES);
    }
}

class IpxeMachine {
    constructor({ script, url, settings, host }) {
        this.host = host;
        this.url = url || '';
        this.fixed = settings || {};
        this.terminal = new IpxeTerminal();
        this.vars = new Map();
        this.uis = new Map();
        this.params = new Map();
        this.secrets = new Set();
        this.images = [];
        this.selected = null;
        this.pairs = { ...IPXE_PAIRS };
        this.colours = {};
        this.checkpoint = null;
        this.steps = 0;
        this.stopped = false;
        this.frames = [this.frame(script, this.url)];
    }

    frame(script, url) {
        return { lines: ipxeParse(script), url, next: 0, line: null, code: 0 };
    }

    stop() {
        this.stopped = true;
        this.vars.clear();
        this.params.clear();
        this.uis.clear();
        this.checkpoint = null;
    }

    save() {
        const vars = new Map([...this.vars].filter(([name]) => !this.secrets.has(name)));
        this.checkpoint = {
            frames: this.frames.map(frame => ({ ...frame, line: frame.line && { ...frame.line } })),
            uis: new Map(this.uis),
            vars,
            images: [...this.images],
            selected: this.selected,
            pairs: { ...this.pairs },
            colours: { ...this.colours },
        };
        const line = this.checkpoint.frames[this.checkpoint.frames.length - 1].line;
        line.position = line.start;
        line.process = true;
    }

    restore() {
        const saved = this.checkpoint;
        this.frames = saved.frames.map(frame => ({ ...frame, line: frame.line && { ...frame.line } }));
        this.uis = new Map(saved.uis);
        this.vars = new Map(saved.vars);
        this.images = [...saved.images];
        this.selected = saved.selected;
        this.pairs = { ...saved.pairs };
        this.colours = { ...saved.colours };
        this.params.clear();
        this.terminal.clear();
        this.steps = 0;
    }

    print(text) {
        const masked = this.mask(text);
        this.terminal.write(masked);
        this.host.printed(masked);
    }

    mask(text) {
        let masked = text;
        for (const name of this.secrets) {
            const value = this.vars.get(name);
            for (const written of value ? [value, encodeURIComponent(value), encodeURI(value)] : []) masked = masked.split(written).join('****');
        }
        return masked;
    }

    fail(error, message) {
        if (message) this.print(message + '\n');
        return error;
    }

    setting(reference) {
        const [name, type] = reference.split(':');
        let value = this.vars.get(name);
        if (value === undefined && Object.hasOwn(this.fixed, name)) value = this.fixed[name];
        if (value === undefined) {
            if (name.includes('/') || /^[0-9]+$/.test(name) || IPXE_CLIENT_SETTINGS.has(name)) this.host.note('setting', name);
            return '';
        }
        if (!type || ['string', 'ipv4', 'ipv6'].includes(type)) return value;
        if (type === 'uristring') return encodeURIComponent(value);
        if (/^([0-9a-f]{2}:){5}[0-9a-f]{2}$/i.test(value)) {
            if (type === 'hexhyp') return value.replaceAll(':', '-');
            if (type === 'hexraw') return value.replaceAll(':', '');
            if (type === 'hex') return value;
        }
        this.host.note('setting', reference);
        return value;
    }

    expand(token) {
        let text = token;
        for (let round = 0; round < 100; round++) {
            let start = -1;
            let end = -1;
            for (let index = 0; index < text.length; index++) {
                if (text.startsWith('${', index)) start = index;
                if (start >= 0 && text[index] === '}') {
                    end = index;
                    break;
                }
            }
            if (end < 0) return text;
            text = text.slice(0, start) + this.setting(text.slice(start + 2, end)) + text.slice(end + 1);
        }
        this.host.note('expansion', token);
        return '';
    }

    async run() {
        while (!this.stopped) {
            if (!this.frames.length) return;
            if (++this.steps > IPXE_STEP_LIMIT) {
                this.host.stuck();
                return;
            }
            await this.step();
        }
    }

    async step() {
        const frame = this.frames[this.frames.length - 1];
        if (!frame.line) {
            if (frame.next >= frame.lines.length) {
                this.finish(frame.code);
                return;
            }
            frame.line = { tokens: ipxeTokens(frame.lines[frame.next++].command), position: 0, start: 0, process: true, code: 0, join: null };
        }
        const line = frame.line;
        line.start = line.position;
        let end = line.position;
        line.join = null;
        while (end < line.tokens.length) {
            const token = line.tokens[end];
            if (token.startsWith('#')) break;
            if (token === '||' || token === '&&' || token === ';') {
                line.join = token;
                break;
            }
            end++;
        }
        const words = line.tokens.slice(line.position, end);
        line.position = end + 1;
        if (!line.process) {
            this.complete(frame, line.code);
            return;
        }
        const result = await this.execute(words.map(word => this.expand(word)));
        if (this.stopped || result === 'restored' || result === 'chained') return;
        if (result && typeof result === 'object') {
            if (result.exit) this.finish(result.code);
            else Object.assign(frame, { line: null, code: 0 });
            return;
        }
        this.complete(frame, result);
    }

    complete(frame, code) {
        const line = frame.line;
        line.code = code;
        if (line.join) {
            line.process = line.join === ';' || (line.join === '&&' ? !code : !!code);
            return;
        }
        frame.line = null;
        frame.code = code;
        if (code) this.finish(code, line.tokens.join(' '));
    }

    finish(code, command) {
        this.frames.pop();
        const parent = this.frames[this.frames.length - 1];
        if (!parent) {
            this.host.ended({ code, command, localboot: !!this.vars.get('localboot') });
            return;
        }
        if (code) this.print(`Could not boot: ${IPXE_ERRORS[code]}\n`);
        this.complete(parent, code);
    }

    async execute(argv) {
        if (!argv.length) return 0;
        const name = argv[0];
        const command = Object.hasOwn(IPXE_COMMANDS, name) ? IPXE_COMMANDS[name] : null;
        if (!command) {
            if (IPXE_SKIPPED_COMMANDS.has(name)) {
                this.host.note('command', this.mask(argv.join(' ')));
                return 0;
            }
            this.host.note('unknown', name);
            return this.fail('ENOEXEC', `${name}: command not found`);
        }
        try {
            return await command.call(this, argv);
        } catch (error) {
            if (!(error instanceof IpxeOptionError)) throw error;
            return this.fail('EINVAL', error.message);
        }
    }

    ui(name) {
        const ui = this.uis.get(name || '');
        if (!ui) this.print(name ? `"${name}": no such user interface\n` : 'No default user interface\n');
        return ui;
    }

    resolve(reference) {
        const frame = this.frames[this.frames.length - 1];
        try {
            return new URL(reference, frame.url || undefined).href;
        } catch {
            return reference;
        }
    }

    acquire(reference, options, args) {
        let image = this.images.find(candidate => candidate.name === reference);
        if (!image) {
            const url = this.resolve(reference);
            const name = url.split(/[?#]/)[0].split('/').pop();
            image = { name, url, args: '' };
            this.images.push(image);
            this.print(`${url.split(/[?#]/)[0]}... `);
            this.print(this.host.notFetched() + '\n');
        }
        if (options.name) image.name = options.name;
        if (args.length) image.args = args.join(' ');
        return image;
    }

    async leave(outcome) {
        const answer = await this.host.outcome(outcome);
        if (answer === 'back') {
            this.restore();
            return 'restored';
        }
        this.steps = 0;
        return answer === 'fail' ? 'EIO' : 0;
    }

    describe(image) {
        return {
            kind: 'boot',
            kernel: { url: this.mask(image.url), args: this.mask(image.args) },
            initrds: this.images.filter(other => other !== image).map(other => ({ name: other.name, url: this.mask(other.url), args: this.mask(other.args) })),
        };
    }

    async chain(argv) {
        const { options, rest } = ipxeOptions(argv, IPXE_IMAGE_OPTIONS);
        if (!rest.length) {
            if (this.selected) return this.leave(this.describe(this.selected));
            this.print('No image selected\n');
            return 0;
        }
        const known = this.images.find(image => image.name === rest[0]);
        if (known) {
            if (rest.length > 1) known.args = rest.slice(1).join(' ');
            return this.leave(this.describe(known));
        }
        let [reference, list] = rest[0].split('##params');
        let params = null;
        if (list !== undefined) {
            params = this.params.get(list.replace(/^=/, ''));
            if (!params) return this.fail('ENOENT', 'Could not start download: ' + IPXE_ERRORS.ENOENT);
            this.params.delete(list.replace(/^=/, ''));
        }
        const url = this.resolve(reference);
        const shown = this.mask(url);
        if (!options.quiet) this.print(`${shown.split(/[?#]/)[0]}... `);
        const reply = shown === url ? await this.host.request({ url, params: params && Object.fromEntries(params) }) : { handled: false };
        if (params) params.clear();
        if (this.stopped) return 0;
        if (reply.blocked || reply.failed) {
            this.print('\n');
            return this.leave({ kind: reply.blocked ? 'administrator' : 'error', message: reply.failed });
        }
        if (!reply.handled) {
            this.print(this.host.notFetched() + '\n');
            return this.leave({ kind: 'chain', url: shown, args: this.mask(rest.slice(1).join(' ')), initrds: this.describe({}).initrds });
        }
        this.host.answered(reply);
        if (reply.status !== 200) {
            const error = ipxeStatusError(reply.status);
            this.print(`${IPXE_ERRORS[error]}\n`);
            return error;
        }
        this.print('ok\n');
        if (!/^#!(ipxe|gpxe)\s/.test(reply.script || '')) return this.fail('ENOEXEC', `Could not boot: ${IPXE_ERRORS.ENOEXEC}`);
        if (this.frames.length >= IPXE_CHAIN_LIMIT) {
            this.host.stuck();
            this.stopped = true;
            return 0;
        }
        const child = this.frame(reply.script, url);
        if (options.replace) this.frames.splice(0, this.frames.length, child);
        else this.frames.push(child);
        return 'chained';
    }

    async choose(argv) {
        const { options, rest } = ipxeOptions(argv, { menu: ['m', true], default: ['d', true], timeout: ['t', true], retimeout: ['r', true], keep: ['k', false] }, 1, 1);
        const timeout = options.timeout === undefined ? 0 : ipxeInteger(options.timeout);
        const retimeout = options.retimeout === undefined ? 0 : ipxeInteger(options.retimeout);
        const ui = this.ui(options.menu);
        if (!ui) return 'ENOENT';
        const named = ui.items.filter(item => item.name !== null);
        let choice = null;
        if (named.length) {
            this.save();
            let current = ui.items.indexOf(named[0]);
            ui.items.forEach((item, index) => {
                if (item.name === null) return;
                if (options.default !== undefined ? item.name === options.default : item.default) current = index;
            });
            choice = await this.host.menu({ title: ui.title, items: ui.items, current, timeout, retimeout });
            this.steps = 0;
            this.terminal.clear();
        }
        if (!options.keep) this.uis.delete(options.menu || '');
        if (!choice) return named.length ? 'ECANCELED' : 'ENOENT';
        this.vars.set(rest[0].split(':')[0], choice.name);
        return 0;
    }

    async present(argv) {
        const { options } = ipxeOptions(argv, { form: ['f', true], keep: ['k', false] }, 0, 0);
        const ui = this.ui(options.form);
        if (!ui) return 'ENOENT';
        const inputs = ui.items.filter(item => item.name !== null);
        let values = null;
        if (inputs.length) {
            for (const item of inputs) if (item.secret) this.secrets.add(item.name.split(':')[0]);
            values = await this.host.form({ title: ui.title, items: ui.items.map(item => ({ ...item, value: item.name === null ? '' : this.vars.get(item.name.split(':')[0]) || '' })) });
            this.steps = 0;
            this.terminal.clear();
        }
        if (!options.keep) this.uis.delete(options.form || '');
        if (!values) return inputs.length ? 'ECANCELED' : 'EINVAL';
        for (const [name, value] of Object.entries(values)) this.store(name, value);
        return 0;
    }

    store(name, value) {
        const key = name.split(':')[0];
        if (value) this.vars.set(key, value);
        else this.vars.delete(key);
    }
}

function ipxeCreateUI(argv) {
    const { options, rest } = ipxeOptions(argv, { name: ['n', true], delete: ['d', false] });
    this.uis.delete(options.name || '');
    if (!options.delete) this.uis.set(options.name || '', { title: rest.join(' '), items: [] });
    return 0;
}

function ipxeAddImage(argv) {
    const { options, rest } = ipxeOptions(argv, IPXE_IMAGE_OPTIONS, 1);
    const image = this.acquire(rest[0], options, rest.slice(1));
    if (['kernel', 'imgselect', 'imgload'].includes(argv[0])) this.selected = image;
    return 0;
}

const IPXE_COMMANDS = {
    menu: ipxeCreateUI,
    form: ipxeCreateUI,
    item(argv) {
        const { options, rest } = ipxeOptions(argv, { menu: ['m', true], form: ['f', true], key: ['k', true], default: ['d', false], secret: ['s', false], gap: ['g', false] });
        const key = options.key === undefined ? 0 : ipxeKey(options.key);
        const name = options.gap || !rest.length ? null : rest.shift();
        const ui = this.ui(options.menu || options.form);
        if (!ui) return 'ENOENT';
        ui.items = [...ui.items, { name, text: rest.join(' '), key, default: !!options.default, secret: !!options.secret }];
        return 0;
    },
    choose(argv) { return this.choose(argv); },
    present(argv) { return this.present(argv); },
    echo(argv) {
        const { options, rest } = ipxeOptions(argv, { n: ['n', false] });
        this.print(rest.join(' ') + (options.n ? '' : '\n'));
        return 0;
    },
    goto(argv) {
        const { rest } = ipxeOptions(argv, {}, 1, 1);
        const frame = this.frames[this.frames.length - 1];
        const index = frame.lines.findIndex(line => line.label === rest[0]);
        if (index < 0) {
            this.host.note('label', rest[0]);
            return 'ENOENT';
        }
        frame.next = index;
        return { goto: true };
    },
    exit(argv) {
        const { rest } = ipxeOptions(argv, {}, 0, 1);
        return { exit: true, code: rest.length && ipxeInteger(rest[0]) ? 'ESTATUS' : 0 };
    },
    isset(argv) {
        return ipxeOptions(argv, {}, 1, 1).rest[0] ? 0 : 'ENOENT';
    },
    iseq(argv) {
        const { rest } = ipxeOptions(argv, {}, 2, 2);
        return rest[0] === rest[1] ? 0 : 'ERANGE';
    },
    set(argv) {
        const { rest } = ipxeOptions(argv, {}, 1);
        this.store(rest[0], rest.slice(1).join(' '));
        return 0;
    },
    clear(argv) {
        this.vars.delete(ipxeOptions(argv, {}, 1, 1).rest[0].split(':')[0]);
        return 0;
    },
    inc(argv) {
        const { rest } = ipxeOptions(argv, {}, 1, 2);
        const value = Number(this.vars.get(rest[0]) || 0) + (rest.length > 1 ? ipxeInteger(rest[1]) : 1);
        this.vars.set(rest[0], String(value));
        return 0;
    },
    show(argv) {
        const { options, rest } = ipxeOptions(argv, { quiet: ['q', false] }, 1, 1);
        const value = this.setting(rest[0]);
        if (!value) return this.fail('ENOENT', `Could not find "${rest[0]}": ${IPXE_ERRORS.ENOENT}`);
        this.print(`${options.quiet ? '' : `${rest[0]} = `}${value}\n`);
        return 0;
    },
    async read(argv) {
        const { options, rest } = ipxeOptions(argv, { timeout: ['t', true] }, 1, 1);
        const key = rest[0].split(':')[0];
        const value = await this.host.read({ value: this.vars.get(key) || '', timeout: options.timeout === undefined ? 0 : ipxeInteger(options.timeout) });
        this.steps = 0;
        if (value === null) return 'ECANCELED';
        this.print(value + '\n');
        this.store(key, value);
        return 0;
    },
    async login(argv) {
        ipxeOptions(argv, {}, 0, 0);
        this.secrets.add('password');
        const values = await this.host.form({
            title: '',
            items: [
                { name: 'username', text: 'Username:', key: 0, secret: false, value: this.vars.get('username') || '' },
                { name: 'password', text: 'Password:', key: 0, secret: true, value: '' },
            ],
        });
        this.steps = 0;
        this.terminal.clear();
        if (!values) return this.fail('ECANCELED', `Could not set credentials: ${IPXE_ERRORS.ECANCELED}`);
        for (const [name, value] of Object.entries(values)) this.store(name, value);
        return 0;
    },
    async prompt(argv) {
        const { options, rest } = ipxeOptions(argv, { key: ['k', true], timeout: ['t', true] });
        const text = rest.join(' ');
        const key = options.key === undefined ? 0 : ipxeKey(options.key);
        this.print(text);
        const pressed = await this.host.prompt({ key, timeout: options.timeout === undefined ? 0 : ipxeInteger(options.timeout) });
        this.steps = 0;
        this.terminal.write('\b'.repeat(text.length));
        if (pressed === null) return 'ETIMEDOUT';
        return key && pressed !== key ? 'ECANCELED' : 0;
    },
    async sleep(argv) {
        const seconds = ipxeInteger(ipxeOptions(argv, {}, 1, 1).rest[0]);
        return await this.host.sleep(seconds) ? 0 : 'ECANCELED';
    },
    params(argv) {
        const { options } = ipxeOptions(argv, { name: ['n', true], method: ['m', true], delete: ['d', false] }, 0, 0);
        this.params.delete(options.name || '');
        if (!options.delete) this.params.set(options.name || '', new Map());
        return 0;
    },
    param(argv) {
        const { options, rest } = ipxeOptions(argv, { params: ['p', true], header: ['H', false] }, 1);
        const list = this.params.get(options.params || '');
        if (!list) return this.fail('ENOENT', options.params ? `"${options.params}": no such parameter list` : 'No default parameter list');
        if (!options.header) list.set(rest[0], rest.slice(1).join(' '));
        return 0;
    },
    chain(argv) { return this.chain(argv); },
    boot(argv) { return this.chain(argv); },
    imgexec(argv) { return this.chain(argv); },
    kernel: ipxeAddImage,
    imgselect: ipxeAddImage,
    imgload: ipxeAddImage,
    initrd: ipxeAddImage,
    module: ipxeAddImage,
    imgfetch: ipxeAddImage,
    imgargs(argv) {
        const { options, rest } = ipxeOptions(argv, IPXE_IMAGE_OPTIONS, 1);
        this.acquire(rest[0], options, []).args = rest.slice(1).join(' ');
        return 0;
    },
    imgfree(argv) {
        const { rest } = ipxeOptions(argv, {});
        this.images = rest.length ? this.images.filter(image => !rest.includes(image.name)) : [];
        if (!this.images.includes(this.selected)) this.selected = null;
        return 0;
    },
    shim() {
        return 0;
    },
    sanboot(argv) {
        const { options, rest } = ipxeOptions(argv, { drive: ['d', true], 'no-describe': ['n', false], keep: ['k', false], filename: ['f', true], extra: ['e', true], label: ['l', true], uuid: ['u', true] });
        const drive = options.drive === undefined ? 0x80 : ipxeInteger(options.drive);
        return this.leave({ kind: rest.length ? 'sanboot' : 'disk', drive: `0x${drive.toString(16)}`, urls: rest.map(url => this.mask(url)) });
    },
    sanhook(argv) {
        this.host.note('command', argv.join(' '));
        return 0;
    },
    sanunhook(argv) {
        this.host.note('command', argv.join(' '));
        return 0;
    },
    shell() {
        this.print('iPXE> ');
        return this.leave({ kind: 'shell' });
    },
    reboot() {
        return this.leave({ kind: 'reboot' });
    },
    poweroff() {
        return this.leave({ kind: 'poweroff' });
    },
    console(argv) {
        const { options } = ipxeOptions(argv, { x: ['x', true], y: ['y', true], left: ['l', true], right: ['r', true], top: ['t', true], bottom: ['b', true], depth: ['d', true], picture: ['p', true], keep: ['k', false] }, 0, 0);
        if (options.picture) this.host.note('picture', options.picture);
        if (options.x || options.y) this.host.note('resolution', `${options.x || '?'} x ${options.y || '?'}`);
        this.terminal.clear();
        return 0;
    },
    colour(argv) {
        const { options, rest } = ipxeOptions(argv, { basic: ['b', true], rgb: ['r', true] }, 1, 1);
        const index = ipxeInteger(rest[0]);
        if (options.rgb !== undefined) this.colours[index] = '#' + (ipxeInteger(options.rgb) & 0xffffff).toString(16).padStart(6, '0');
        else if (options.basic !== undefined) this.colours[index] = IPXE_PALETTE[ipxeInteger(options.basic)];
        else delete this.colours[index];
        if (options.rgb !== undefined) this.host.note('rgb', argv.join(' '));
        return 0;
    },
    cpair(argv) {
        const { options, rest } = ipxeOptions(argv, { foreground: ['f', true], background: ['b', true] }, 1, 1);
        const name = IPXE_PAIR_NAMES[ipxeInteger(rest[0])];
        if (!name) return this.fail('EINVAL', `Could not define colour pair: ${IPXE_ERRORS.EINVAL}`);
        this.pairs[name] = [options.foreground === undefined ? 9 : ipxeInteger(options.foreground), options.background === undefined ? 9 : ipxeInteger(options.background)];
        return 0;
    },
};

let bootMenuEmulatorCount = 0;

function emulatorText(key, params = {}) {
    return t(`emulator.${key}`).replace(/\{\{(\w+)\}\}/g, (whole, name) => (name in params ? String(params[name]) : whole));
}

function emulatorElement(tag, className, text) {
    const element = document.createElement(tag);
    if (className) element.className = className;
    if (text !== undefined) element.textContent = text;
    return element;
}

function ipxeCentred(text) {
    return ' '.repeat(Math.max(0, Math.floor((IPXE_COLUMNS - text.length) / 2))) + text;
}

class BootMenuEmulator {
    constructor(container, { reload } = {}) {
        this.id = `emulator-${++bootMenuEmulatorCount}`;
        this.reload = reload || (() => this.restart());
        this.menu = null;
        this.machine = null;
        this.view = null;
        this.notes = new Map();
        this.wait = null;
        this.counting = false;
        this.build(container);
        setInterval(() => this.tick(), 1000);
        document.addEventListener('change', event => {
            if (event.target.id === 'lang-select' || event.target.id === 'login-lang-select') setTimeout(() => this.relabel());
        });
    }

    build(container) {
        this.root = emulatorElement('div', 'emulator');
        const toolbar = emulatorElement('div', 'emulator-toolbar');
        const label = emulatorElement('label', 'emulator-firmware');
        label.append(this.label(emulatorElement('span'), 'firmware'));
        this.firmware = emulatorElement('select');
        for (const [value, text] of [['efi', 'UEFI'], ['pcbios', 'BIOS']]) {
            const option = emulatorElement('option', '', text);
            option.value = value;
            this.firmware.append(option);
        }
        this.firmware.addEventListener('change', () => this.restart());
        label.append(this.firmware);
        this.countdownButton = this.button('countdown_start', () => this.toggleCountdown());
        this.countdownButton.classList.add('emulator-countdown');
        this.escapeButton = this.button('escape', () => this.escape());
        this.moveButtons = [['up', 'ArrowUp'], ['down', 'ArrowDown']].map(([name, key]) => this.button(name, () => this.press(key)));
        this.enterButton = this.button('enter', () => this.press('Enter'));
        toolbar.append(label, this.button('restart', () => this.restart()), ...this.moveButtons, this.enterButton, this.escapeButton, this.countdownButton);
        this.help = this.label(emulatorElement('p', 'emulator-help'), 'help');
        this.help.id = `${this.id}-help`;
        this.selection = emulatorElement('p', 'emulator-selection');
        this.selection.id = `${this.id}-selection`;
        this.frame = emulatorElement('div', 'emulator-frame');
        this.screen = emulatorElement('div', 'emulator-screen');
        this.frame.append(this.screen);
        this.status = emulatorElement('p', 'emulator-status');
        this.status.setAttribute('role', 'status');
        this.status.id = `${this.id}-status`;
        this.log = emulatorElement('div', 'emulator-log');
        this.log.setAttribute('role', 'log');
        this.outcome = emulatorElement('section', 'emulator-outcome');
        this.outcome.hidden = true;
        this.outcome.addEventListener('keydown', event => {
            if (event.key !== 'Escape' || !this.view?.back) return;
            event.preventDefault();
            event.stopPropagation();
            this.view.back();
        });
        this.noteList = emulatorElement('ul', 'emulator-notes');
        this.noteList.hidden = true;
        const stage = emulatorElement('div', 'emulator-stage');
        stage.append(this.frame, this.outcome);
        this.root.append(toolbar, this.help, stage, this.selection, this.status, this.noteList, this.log);
        container.append(this.root);
    }

    label(element, key) {
        element.dataset.i18n = `emulator.${key}`;
        element.textContent = emulatorText(key);
        return element;
    }

    button(key, action) {
        const button = this.label(emulatorElement('button', 'btn btn-sm read-ok'), key);
        button.type = 'button';
        button.addEventListener('click', action);
        return button;
    }

    load(menu) {
        this.menu = menu;
        this.restart();
    }

    stop() {
        if (this.machine) this.machine.stop();
        this.machine = null;
        this.menu = null;
        this.counting = false;
        this.wait = null;
        this.view = null;
        this.screen.replaceChildren();
        this.mounted = null;
        this.log.replaceChildren();
        this.outcome.hidden = true;
        this.outcome.replaceChildren();
        this.status.textContent = '';
        this.selection.textContent = '';
        this.clearNotes();
    }

    restart() {
        if (!this.menu) return;
        const focused = this.root.contains(document.activeElement) && this.screenHasFocus();
        const { script, script_url: url, mac } = this.menu;
        if (this.machine) this.machine.stop();
        this.counting = false;
        this.wait = null;
        this.clearNotes();
        this.log.replaceChildren();
        const known = mac && mac !== 'unknown' ? { mac, 'net0/mac': mac } : {};
        const settings = { ...known, platform: this.firmware.value, buildarch: this.firmware.value === 'efi' ? 'x86_64' : 'i386' };
        const machine = new IpxeMachine({ script: script || '', url, settings, host: this.host(() => machine === this.machine) });
        this.machine = machine;
        this.show({ kind: 'text' }, focused);
        this.run(machine);
    }

    run(machine) {
        machine.run().catch(error => {
            if (machine !== this.machine) return;
            console.error('Boot menu emulator stopped:', error);
            this.finish({ kind: 'error', message: error.message });
        });
    }

    host(current) {
        const guard = (method, idle) => (...values) => (current() ? method.apply(this, values) : idle);
        const never = new Promise(() => {});
        return {
            printed: guard(this.printed),
            note: guard(this.note),
            notFetched: () => emulatorText('not_fetched'),
            menu: guard(this.showMenu, never),
            form: guard(this.showForm, never),
            prompt: guard(this.showPrompt, never),
            read: guard(this.showRead, never),
            sleep: guard(this.showSleep, never),
            outcome: guard(this.showOutcome, never),
            request: guard(this.request, never),
            answered: guard(this.answered),
            ended: guard(result => this.finish({ kind: result.localboot ? 'local' : result.code ? 'stopped' : 'finished', ...result })),
            stuck: guard(() => this.finish({ kind: 'loop' })),
        };
    }

    canTestPasswords() {
        return localStorage.getItem('bootimus_is_admin') === 'true';
    }

    async request({ url, params }) {
        const fields = params ? { ...params } : {};
        if (!fields.session) delete fields.session;
        const secret = 'password' in fields || 'session' in fields;
        const draft = this.menu.draft || null;
        if (!/^https?:/.test(url)) return { handled: false };
        if (secret && new URL(url).pathname !== '/boot-auth') return { handled: false };
        if (secret && !this.canTestPasswords()) return { blocked: true };
        try {
            const address = `${API_BASE}/clients/menu-preview/request`;
            let response;
            if (secret) {
                response = await authFetch(address, {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ url, params: fields, draft }),
                });
            } else {
                const query = new URLSearchParams({ url });
                for (const name of ['action', 'mac', 'image']) if (fields[name] !== undefined) query.set(name, fields[name]);
                if (draft) query.set('draft', JSON.stringify(draft));
                response = await authFetch(`${address}?${query}`);
            }
            const result = await response.json();
            return result.success ? result.data : { failed: result.error || response.statusText };
        } catch (error) {
            return { failed: error.message };
        }
    }

    answered(reply) {
        if (reply.kind === 'boot-event') this.note('event', '');
        if (reply.message) this.note(reply.status === 429 ? 'limited' : 'refused', reply.message);
    }

    note(kind, detail) {
        const key = `${kind} ${detail}`;
        if (this.notes.has(key) || this.notes.size >= 30) return;
        const item = emulatorElement('li', '', emulatorText(`note_${kind}`, { detail }));
        this.notes.set(key, { kind, detail, item });
        this.noteList.append(item);
        this.noteList.hidden = false;
    }

    clearNotes() {
        this.notes.clear();
        this.noteList.replaceChildren();
        this.noteList.hidden = true;
    }

    printed(text) {
        if (this.view?.kind === 'text') this.renderText();
        for (const line of text.split('\n')) if (line.trim()) this.log.append(emulatorElement('div', '', line));
        while (this.log.childElementCount > 60) this.log.firstElementChild.remove();
    }

    screenHasFocus() {
        return this.screen.contains(document.activeElement) || this.outcome.contains(document.activeElement);
    }

    show(view, focus = this.screenHasFocus()) {
        this.view = view;
        this.outcome.hidden = true;
        this.outcome.replaceChildren();
        if (view.kind === 'menu') this.renderMenu();
        else if (view.kind === 'form') this.renderForm();
        else this.renderText();
        this.updateControls();
        if (focus) this.focus();
    }

    focus() {
        const target = this.screen.querySelector('input, [tabindex="0"]');
        if (target) target.focus({ preventScroll: true });
    }

    colour(index, bold, fallback) {
        if (index > 7) return fallback;
        return (this.machine && this.machine.colours[index]) || (bold ? IPXE_BRIGHT : IPXE_PALETTE)[index];
    }

    paint(element, pair, bold = false) {
        const [foreground, background] = (this.machine ? this.machine.pairs : IPXE_PAIRS)[pair];
        element.style.color = this.colour(foreground, bold, bold ? '#ffffff' : '#aaaaaa');
        element.style.background = this.colour(background, false, '#000000');
        if (bold) element.style.fontWeight = '700';
        return element;
    }

    row(text, pair, bold = false, margin = 0) {
        const row = emulatorElement('div', 'emulator-row');
        const width = IPXE_COLUMNS - 2 * margin;
        const cells = this.paint(emulatorElement('span', '', text.slice(0, width).padEnd(width)), pair, bold);
        if (margin) row.append(' '.repeat(margin), cells, ' '.repeat(margin));
        else row.append(cells);
        return row;
    }

    mount(key, pair, role, label, rows) {
        const focused = this.screen.contains(document.activeElement);
        let surface = this.screen.firstElementChild;
        const reuse = surface && this.mounted === key;
        if (!reuse) {
            surface = emulatorElement('div', 'emulator-surface');
            surface.setAttribute('role', role);
            if (role !== 'form') {
                surface.tabIndex = 0;
                surface.addEventListener('keydown', event => this.key(event));
            }
            this.mounted = key;
        }
        this.paint(surface, pair);
        if (surface.getAttribute('aria-label') !== label) surface.setAttribute('aria-label', label);
        surface.setAttribute('aria-describedby', `${this.selection.id} ${this.help.id}`);
        surface.replaceChildren(...rows);
        if (!reuse) {
            this.screen.replaceChildren(surface);
            if (focused) this.focus();
        }
        return surface;
    }

    renderText() {
        const lines = this.machine ? this.machine.terminal.rows : [];
        const rows = Array.from({ length: IPXE_LINES }, (_, index) => this.row(lines[index] || '', 'default'));
        this.mount('text', 'default', 'group', emulatorText('screen_text'), rows);
    }

    renderMenu() {
        const view = this.view;
        const page = Math.floor(view.current / IPXE_MENU_ROWS) * IPXE_MENU_ROWS;
        const width = IPXE_COLUMNS - 2;
        const blank = (text = '', pair = 'normal', bold = false) => {
            const row = this.row(text, pair, bold);
            row.setAttribute('aria-hidden', 'true');
            return row;
        };
        const named = view.items.filter(item => item.name !== null);
        const rows = [blank(), blank(ipxeCentred(view.title.slice(0, width)), 'normal', true), blank(page > 0 ? '   ...' : '', 'separator')];
        let section = null;
        for (let offset = 0; offset < IPXE_MENU_ROWS; offset++) {
            const index = page + offset;
            const item = view.items[index];
            if (!item) {
                section = null;
                rows.push(blank());
                continue;
            }
            const selected = index === view.current;
            const row = this.row(selected ? this.selectedText() : `  ${item.text.slice(0, width - 4)}`, selected ? 'select' : item.name === null ? 'separator' : 'normal', selected, 1);
            if (item.name === null) {
                row.setAttribute('aria-hidden', 'true');
                if (item.text) {
                    section = emulatorElement('div');
                    section.setAttribute('role', 'group');
                    section.setAttribute('aria-label', item.text);
                    section.append(row);
                    rows.push(section);
                    continue;
                }
                section = null;
            } else {
                row.id = `${this.id}-item-${index}`;
                row.setAttribute('role', 'option');
                row.setAttribute('aria-selected', String(selected));
                row.setAttribute('aria-label', item.text);
                row.setAttribute('aria-posinset', String(named.indexOf(item) + 1));
                row.setAttribute('aria-setsize', String(named.length));
                row.classList.add('emulator-item');
                row.addEventListener('click', () => this.choose(index));
            }
            if (section) section.append(row);
            else rows.push(row);
        }
        rows.push(blank(page + IPXE_MENU_ROWS < view.items.length ? '   ...' : '', 'separator'), blank());
        this.mount(view, 'normal', 'listbox', emulatorText('screen_menu', { title: view.title }), rows)
            .setAttribute('aria-activedescendant', `${this.id}-item-${view.current}`);
    }

    selectedText() {
        const width = IPXE_COLUMNS - 2;
        const text = `  ${this.view.items[this.view.current].text.slice(0, width - 4)}`;
        if (!this.wait?.remaining) return text;
        const timer = `(${this.wait.remaining})`;
        return text.padEnd(width - 2 - timer.length).slice(0, width - 2 - timer.length) + timer;
    }

    renderTimer() {
        const cells = this.screen.querySelector('[aria-selected="true"] > span');
        if (cells) cells.textContent = this.selectedText().padEnd(IPXE_COLUMNS - 2);
    }

    renderForm() {
        const view = this.view;
        const rows = Array.from({ length: IPXE_LINES }, () => ['', 'normal', false]);
        rows[1] = [ipxeCentred(view.title), 'normal', true];
        rows[IPXE_LINES - 2] = [ipxeCentred('Ctrl-X - save changes     Ctrl-C - discard changes'), 'normal', false];
        const labels = view.items.filter(item => item.text).length;
        const inputs = view.items.filter(item => item.name !== null).length;
        let space = IPXE_LINES - 3 - IPXE_MENU_ROW - labels - inputs * 2;
        const between = view.items.length - 1 <= space ? 1 : 0;
        if (between) space -= view.items.length - 1;
        const after = labels <= space ? 1 : 0;
        if (after) space -= labels;
        let line = IPXE_MENU_ROW + Math.max(0, Math.floor(space / 2));
        const boxes = [];
        for (const item of view.items) {
            if (item.text) {
                if (rows[line]) rows[line] = [ipxeCentred(item.text), 'normal', false];
                line += 1 + after;
            }
            if (item.name !== null) {
                boxes.push({ item, line });
                line += 2;
            }
            line += between;
        }
        const label = emulatorText('screen_form', { title: view.title });
        this.mount(view, 'normal', 'form', label, [
            ...rows.map(([text, pair, bold]) => this.row(text, pair, bold)),
            ...boxes.map(({ item, line: position }) => this.renderInput(item, position)),
        ]);
    }

    renderInput(item, line) {
        const box = this.paint(emulatorElement('div', 'emulator-input'), 'edit');
        box.style.top = `calc(${line} * var(--emulator-line))`;
        const drawn = emulatorElement('span');
        drawn.setAttribute('aria-hidden', 'true');
        const input = emulatorElement('input');
        input.type = item.secret ? 'password' : 'text';
        input.value = item.value;
        input.dataset.name = item.name;
        input.autocomplete = item.secret ? 'one-time-code' : 'off';
        input.spellcheck = false;
        input.autocapitalize = 'none';
        input.setAttribute('aria-label', item.text || item.name);
        input.setAttribute('aria-describedby', `${this.status.id} ${this.help.id}`);
        input.setAttribute('data-lpignore', 'true');
        input.setAttribute('data-1p-ignore', '');
        const draw = () => {
            const text = item.secret ? '*'.repeat(input.value.length) : input.value;
            drawn.textContent = text.slice(-39).padEnd(40, '_');
        };
        input.addEventListener('input', draw);
        input.addEventListener('keydown', event => {
            const control = event.ctrlKey && !event.altKey && !event.metaKey ? event.key.toLowerCase() : '';
            if (event.key === 'Escape' || control === 'c') this.submit(false);
            else if (event.key === 'Enter' || control === 'x') this.submit(true, control ? null : input);
            else return;
            event.preventDefault();
            event.stopPropagation();
        });
        draw();
        box.append(drawn, input);
        return box;
    }

    submit(accepted, input) {
        const view = this.view;
        if (view?.kind !== 'form') return;
        const inputs = [...this.screen.querySelectorAll('input')];
        if (input && input !== inputs[inputs.length - 1]) {
            inputs[inputs.indexOf(input) + 1].focus();
            return;
        }
        const values = accepted ? Object.fromEntries(inputs.map(element => [element.dataset.name, element.value])) : null;
        for (const element of inputs) element.value = '';
        this.resume(view, values);
    }

    resume(view, value) {
        if (this.view !== view) return;
        const focus = this.screenHasFocus();
        this.wait = null;
        this.show({ kind: 'text' }, focus);
        view.resolve(value);
    }

    open(view, timeout = 0) {
        return new Promise(resolve => {
            view.resolve = resolve;
            this.wait = timeout ? { remaining: Math.ceil(timeout / 1000) } : null;
            this.show(view);
        });
    }

    async showMenu({ title, items, current, timeout, retimeout }) {
        const index = await this.open({ kind: 'menu', title, items, current, retimeout }, timeout);
        return index === null ? null : items[index];
    }

    showForm({ title, items }) {
        return this.open({ kind: 'form', title, items });
    }

    showPrompt({ timeout }) {
        return this.open({ kind: 'prompt' }, timeout);
    }

    showRead({ value }) {
        return this.open({ kind: 'form', title: emulatorText('read_title'), items: [{ name: 'value', text: '', secret: false, value }] }).then(values => (values ? values.value : null));
    }

    showSleep(seconds) {
        if (!seconds) return Promise.resolve(true);
        return this.open({ kind: 'sleep' }, seconds * 1000);
    }

    choose(index) {
        if (this.view?.kind !== 'menu' || !this.view.items[index] || this.view.items[index].name === null) return;
        this.view.current = index;
        this.resume(this.view, index);
    }

    escape() {
        const view = this.view;
        if (!view) return;
        if (view.kind === 'menu') this.resume(view, null);
        else if (view.kind === 'form') this.submit(false);
        else if (view.kind === 'sleep') this.resume(view, true);
        else if (view.kind === 'prompt') this.resume(view, 27);
        else if (view.back) view.back();
    }

    move(delta, wrap = false) {
        const view = this.view;
        const last = view.items.length - 1;
        let current = view.current + delta;
        let direction = delta >= 0 ? 1 : -1;
        for (let guard = 0; guard <= 2 * last + 2; guard++) {
            if (current < 0 || current > last) {
                if (!wrap) direction = -direction;
                current = direction > 0 ? 0 : last;
            }
            if (view.items[current].name !== null) break;
            current += direction;
        }
        view.current = current;
    }

    press(key) {
        if (key === 'Enter') this.focus();
        if (this.view?.kind === 'form') this.submit(true, [...this.screen.querySelectorAll('input')].pop());
        else this.key({ key, preventDefault() {}, stopPropagation() {} });
    }

    key(event) {
        const view = this.view;
        if (!view || event.altKey || event.metaKey || event.key === 'Tab' || event.key === 'Shift' || event.key === 'Control') return;
        if (view.kind === 'prompt' && (event.key.length === 1 || event.key === 'Enter' || event.key === 'Escape')) {
            event.preventDefault();
            event.stopPropagation();
            this.resume(view, event.key === 'Enter' ? 13 : event.key === 'Escape' ? 27 : event.key.charCodeAt(0));
            return;
        }
        if (view.kind === 'outcome' && event.key === 'Escape' && view.back) {
            event.preventDefault();
            event.stopPropagation();
            view.back();
            return;
        }
        if (view.kind !== 'menu') return;
        const first = Math.floor(view.current / IPXE_MENU_ROWS) * IPXE_MENU_ROWS;
        const moves = {
            ArrowUp: -1,
            ArrowDown: 1,
            PageUp: first - view.current - 1,
            PageDown: first - view.current + IPXE_MENU_ROWS,
            Home: -view.items.length,
            End: view.items.length,
        };
        if (Object.hasOwn(moves, event.key) && !event.ctrlKey) {
            event.preventDefault();
            event.stopPropagation();
            this.touch();
            this.move(moves[event.key]);
        } else if (event.key === 'Enter') {
            event.preventDefault();
            event.stopPropagation();
            this.choose(view.current);
            return;
        } else if (event.key === 'Escape' || (event.ctrlKey && event.key.toLowerCase() === 'c')) {
            event.preventDefault();
            event.stopPropagation();
            this.resume(view, null);
            return;
        } else if (event.key.length === 1) {
            const code = event.ctrlKey ? event.key.toLowerCase().charCodeAt(0) - 96 : event.key.charCodeAt(0);
            const matches = view.items.map((item, index) => ({ item, index })).filter(({ item }) => item.key && item.key === code);
            if (event.ctrlKey && !matches.length) return;
            event.preventDefault();
            event.stopPropagation();
            this.touch();
            const match = matches.find(({ index }) => index >= view.current) || matches[0];
            if (match && match.item.name !== null) {
                this.choose(match.index);
                return;
            }
            if (match) {
                view.current = match.index;
                this.move(1);
            }
        } else {
            return;
        }
        this.renderMenu();
        this.updateControls();
    }

    touch() {
        this.wait = this.view.retimeout ? { remaining: Math.ceil(this.view.retimeout / 1000) } : null;
    }

    toggleCountdown() {
        this.counting = !this.counting;
        this.updateControls();
    }

    tick() {
        const view = this.view;
        if (!this.wait || !view) return;
        if (!this.root.offsetParent) {
            this.counting = false;
            return;
        }
        if (view.kind !== 'sleep' && !this.counting) return;
        this.wait.remaining--;
        if (this.wait.remaining > 0) {
            if (view.kind === 'menu') this.renderTimer();
            return;
        }
        if (view.kind === 'menu') this.resume(view, view.current);
        else this.resume(view, view.kind === 'sleep' ? true : null);
    }

    updateControls() {
        const view = this.view;
        const timed = !!this.wait && view && ['menu', 'prompt'].includes(view.kind);
        this.countdownButton.hidden = !timed;
        for (const button of this.moveButtons) button.hidden = view?.kind !== 'menu';
        this.enterButton.hidden = !['menu', 'form', 'prompt'].includes(view?.kind);
        const named = view?.kind === 'menu' ? view.items.filter(item => item.name !== null) : [];
        const chosen = named.length ? view.items[view.current] : null;
        this.selection.textContent = chosen ? emulatorText('selected', { item: chosen.text, position: named.indexOf(chosen) + 1, count: named.length }) : '';
        this.label(this.countdownButton, this.counting ? 'countdown_pause' : 'countdown_start');
        this.escapeButton.disabled = !view || view.kind === 'text' || (view.kind === 'outcome' && !view.back);
        this.label(this.escapeButton, view?.kind === 'sleep' ? 'skip_wait' : 'escape');
        let text = '';
        if (view?.kind === 'menu') {
            const entries = view.items.filter(item => item.name !== null).length;
            const keys = view.items.filter(item => item.key > 32 && item.key < 127 && item.name !== null).map(item => `${String.fromCharCode(item.key)} = ${item.text}`);
            text = emulatorText('status_menu', { title: view.title, count: entries });
            if (keys.length) text += ' ' + emulatorText('status_keys', { keys: keys.join(', ') });
            const params = { seconds: this.wait?.remaining, item: view.items[view.current].text };
            if (this.wait && !this.counting) text += ' ' + emulatorText('status_held', params);
            else if (this.wait) text = emulatorText('status_running', { item: params.item });
        } else if (view?.kind === 'form') {
            text = emulatorText('status_form');
            if (view.items.some(item => item.secret)) text += ' ' + emulatorText(this.canTestPasswords() ? 'status_password' : 'status_viewer');
        } else if (view?.kind === 'prompt') {
            text = emulatorText(this.wait ? 'status_prompt_timeout' : 'status_prompt', { seconds: this.wait?.remaining });
        } else if (view?.kind === 'sleep') {
            text = emulatorText('status_sleep');
        }
        if (this.status.textContent !== text) this.status.textContent = text;
    }

    showOutcome(outcome) {
        return new Promise(resolve => this.present(outcome, resolve));
    }

    finish(outcome) {
        this.wait = null;
        this.present(outcome, null);
    }

    present(outcome, resolve) {
        const focus = this.screenHasFocus();
        this.wait = null;
        this.show({ kind: 'outcome', outcome, resolve }, false);
        const view = this.view;
        const settle = answer => {
            if (this.view !== view) return;
            const focused = this.screenHasFocus();
            this.show({ kind: 'text' }, focused);
            if (resolve) {
                resolve(answer);
            } else {
                this.machine.restore();
                this.run(this.machine);
            }
        };
        if (this.machine?.checkpoint && !this.machine.stopped) view.back = () => settle('back');
        view.settle = settle;
        this.renderOutcome();
        this.updateControls();
        if (!focus) return;
        this.outcome.querySelector('h3').focus({ preventScroll: true });
        this.outcome.scrollIntoView({ block: 'nearest' });
    }

    renderOutcome() {
        const { outcome, back, resolve, settle } = this.view;
        const heading = emulatorElement('h3', '', emulatorText(`outcome_${outcome.kind}`));
        heading.tabIndex = -1;
        const details = emulatorElement('dl');
        const detail = (key, value) => {
            if (!value) return;
            const row = emulatorElement('div');
            row.append(emulatorElement('dt', '', emulatorText(key)), emulatorElement('dd', '', value));
            details.append(row);
        };
        const buttons = emulatorElement('div', 'emulator-actions');
        this.outcome.setAttribute('aria-label', emulatorText('outcome_label'));
        this.outcome.replaceChildren(heading, emulatorElement('p', '', emulatorText(`explain_${outcome.kind}`)), details, buttons);
        if (outcome.kernel) {
            detail('detail_kernel', outcome.kernel.url);
            detail('detail_arguments', outcome.kernel.args);
        }
        detail('detail_url', outcome.url);
        detail('detail_arguments', outcome.args);
        for (const url of outcome.urls || []) detail('detail_url', url);
        detail('detail_drive', outcome.drive);
        for (const initrd of outcome.initrds || []) detail('detail_initrd', [initrd.url, initrd.args].filter(Boolean).join(' '));
        detail('detail_command', outcome.command);
        detail('detail_error', outcome.message || (outcome.code && IPXE_ERRORS[outcome.code]));
        details.hidden = !details.childElementCount;
        if (back) buttons.append(this.button('back', back));
        if (outcome.kind === 'finished') buttons.append(this.button('reload', () => this.reload()));
        buttons.append(this.button('restart', () => this.restart()));
        if (resolve && ['boot', 'chain', 'sanboot', 'disk'].includes(outcome.kind)) buttons.append(this.button('fail', () => settle('fail')));
        this.outcome.hidden = false;
        if (!this.screenHasFocus()) this.log.append(emulatorElement('div', '', heading.textContent));
    }

    relabel() {
        for (const note of this.notes.values()) note.item.textContent = emulatorText(`note_${note.kind}`, { detail: note.detail });
        if (!this.view) return;
        if (this.view.kind === 'menu') this.renderMenu();
        if (this.view.kind === 'outcome') this.renderOutcome();
        this.updateControls();
    }
}
