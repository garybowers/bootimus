const ABOUT_LANGUAGES = ['en-GB', 'de', 'fr', 'es', 'it', 'nl', 'ru', 'zh-CN'];

const ABOUT_TRANSLATIONS = {
    'about.new_tab': ['(opens in a new tab)', '(öffnet in einem neuen Tab)', '(ouvre un nouvel onglet)', '(se abre en una pestaña nueva)', '(si apre in una nuova scheda)', '(opent in een nieuw tabblad)', '(откроется в новой вкладке)', '(在新标签页中打开)'],
    'about.docs': ['Documentation', 'Dokumentation', 'Documentation', 'Documentación', 'Documentazione', 'Documentatie', 'Документация', '文档'],
    'about.release_notes': ['Release notes', 'Versionshinweise', 'Notes de version', 'Notas de la versión', 'Note di rilascio', 'Release-opmerkingen', 'Что нового', '发行说明'],
    'about.report_bug': ['Report a bug', 'Fehler melden', 'Signaler un bug', 'Informar de un error', 'Segnala un errore', 'Fout melden', 'Сообщить об ошибке', '报告错误'],
    'about.source': ['Source code', 'Quellcode', 'Code source', 'Código fuente', 'Codice sorgente', 'Broncode', 'Исходный код', '源代码'],
    'about.sponsor_text': [
        'Bootimus is free and open source. Sponsors help keep it going.',
        'Bootimus ist kostenlos und quelloffen. Sponsoren helfen, es weiterzuentwickeln.',
        "Bootimus est gratuit et open source. Les sponsors l'aident à continuer.",
        'Bootimus es gratuito y de código abierto. Los patrocinadores ayudan a mantenerlo.',
        'Bootimus è gratuito e open source. Gli sponsor aiutano a portarlo avanti.',
        'Bootimus is gratis en open source. Sponsors helpen het project vooruit.',
        'Bootimus — бесплатная программа с открытым кодом. Спонсоры помогают её развивать.',
        'Bootimus 免费且开源。赞助者帮助它持续发展。',
    ],
    'about.sponsor_action': ['Sponsor', 'Sponsern', 'Sponsoriser', 'Patrocinar', 'Sponsorizza', 'Sponsoren', 'Стать спонсором', '赞助'],
    'about.build': ['Build', 'Build', 'Build', 'Compilación', 'Build', 'Build', 'Сборка', '构建'],
    'about.platform': ['Running on', 'Läuft auf', 'Plateforme', 'Plataforma', 'Piattaforma', 'Draait op', 'Платформа', '运行平台'],
    'about.database': ['Database', 'Datenbank', 'Base de données', 'Base de datos', 'Database', 'Database', 'База данных', '数据库'],
    'about.release': ['Release', 'Release', 'Version publiée', 'Versión publicada', 'Versione rilasciata', 'Release', 'Релиз', '正式版本'],
    'about.development': ['Development build', 'Entwicklungs-Build', 'Build de développement', 'Compilación de desarrollo', 'Build di sviluppo', 'Ontwikkelbuild', 'Сборка для разработки', '开发构建'],
    'about.modified': ['Local changes', 'Lokale Änderungen', 'Modifications locales', 'Cambios locales', 'Modifiche locali', 'Lokale wijzigingen', 'Локальные изменения', '本地修改'],
    'about.features': ['Features', 'Funktionen', 'Fonctionnalités', 'Funciones', 'Funzionalità', 'Functies', 'Функции', '功能'],
    'about.feature.https': ['Admin HTTPS', 'Admin-HTTPS', "HTTPS d'administration", 'HTTPS de administración', 'HTTPS di amministrazione', 'Beheer via HTTPS', 'HTTPS для администрирования', '管理界面 HTTPS'],
    'about.feature.proxy_dhcp': ['Proxy DHCP', 'Proxy-DHCP', 'Proxy DHCP', 'Proxy DHCP', 'Proxy DHCP', 'Proxy-DHCP', 'Proxy DHCP', '代理 DHCP'],
    'about.feature.windows_smb': ['Windows shares', 'Windows-Freigaben', 'Partages Windows', 'Recursos compartidos de Windows', 'Condivisioni Windows', 'Windows-shares', 'Общие папки Windows', 'Windows 共享'],
    'about.feature.ldap': ['LDAP', 'LDAP', 'LDAP', 'LDAP', 'LDAP', 'LDAP', 'LDAP', 'LDAP'],
    'about.feature.sso': ['Single sign-on', 'Single Sign-on', 'Authentification unique', 'Inicio de sesión único', 'Single sign-on', 'Single sign-on', 'Единый вход', '单点登录'],
    'about.state.on': ['on', 'an', 'activé', 'activado', 'attivo', 'aan', 'вкл.', '开'],
    'about.state.off': ['off', 'aus', 'désactivé', 'desactivado', 'non attivo', 'uit', 'выкл.', '关'],
    'about.state.problem': ['not working', 'funktioniert nicht', 'ne fonctionne pas', 'no funciona', 'non funziona', 'werkt niet', 'не работает', '无法工作'],
    'about.copy': ['Copy details', 'Details kopieren', 'Copier les détails', 'Copiar detalles', 'Copia dettagli', 'Details kopiëren', 'Скопировать сведения', '复制详细信息'],
    'about.copied': ['Details copied. They contain no addresses, paths or names.', 'Details kopiert. Sie enthalten keine Adressen, Pfade oder Namen.', "Détails copiés. Ils ne contiennent ni adresse, ni chemin, ni nom.", 'Detalles copiados. No contienen direcciones, rutas ni nombres.', 'Dettagli copiati. Non contengono indirizzi, percorsi o nomi.', 'Details gekopieerd. Ze bevatten geen adressen, paden of namen.', 'Сведения скопированы. В них нет адресов, путей и имён.', '详细信息已复制,不包含地址、路径或名称。'],
    'about.copy_failed': ['The details could not be copied', 'Die Details konnten nicht kopiert werden', "Les détails n'ont pas pu être copiés", 'No se pudieron copiar los detalles', 'Impossibile copiare i dettagli', 'De details konden niet worden gekopieerd', 'Не удалось скопировать сведения', '无法复制详细信息'],
    'about.unavailable': ['Server details could not be loaded.', 'Serverdetails konnten nicht geladen werden.', "Les détails du serveur n'ont pas pu être chargés.", 'No se pudieron cargar los detalles del servidor.', 'Impossibile caricare i dettagli del server.', 'De servergegevens konden niet worden geladen.', 'Не удалось загрузить сведения о сервере.', '无法加载服务器详细信息。'],
};

for (const [key, texts] of Object.entries(ABOUT_TRANSLATIONS)) {
    ABOUT_LANGUAGES.forEach((language, i) => { TRANSLATIONS[language][key] = texts[i]; });
}

const ABOUT_FEATURES = [
    ['https', 'admin_tls', 'Admin HTTPS'],
    ['proxy_dhcp', 'proxy_dhcp', 'Proxy DHCP'],
    ['windows_smb', 'windows_smb', 'Windows shares'],
    ['ldap', 'ldap_enabled', 'LDAP'],
    ['sso', 'oidc_enabled', 'Single sign-on'],
];

let aboutInfo = null;

function aboutFeatureState(value) {
    if (!value || value.startsWith('Disabled')) return 'off';
    return value.startsWith('Requested') ? 'problem' : 'on';
}

function aboutPlatform(info) {
    const { os = '', arch = '' } = info.build || {};
    const system = { linux: 'Linux', windows: 'Windows', darwin: 'macOS', freebsd: 'FreeBSD' }[os] || os;
    const docker = info.configuration?.runtime_mode === 'Docker';
    return [docker ? 'Docker' : '', system, arch].filter(Boolean).join(' · ');
}

function aboutBadge(kind) {
    const badge = document.createElement('span');
    badge.className = `about-badge about-badge-${kind}`;
    badge.textContent = t(`about.${kind}`);
    return badge;
}

function aboutVersionParts(info) {
    const build = info.build || {};
    const version = document.createElement('span');
    version.className = 'about-version';
    version.textContent = info.version || '-';
    const parts = [version];
    if (build.release) parts.push(aboutBadge('release'));
    else if (build.commit || info.version === 'dev') parts.push(aboutBadge('development'));
    if (build.modified) parts.push(aboutBadge('modified'));
    return parts;
}

function aboutBuildParts(build) {
    if (!/^[0-9a-f]{7,64}$/.test(build?.commit || '')) return [];
    const link = document.createElement('a');
    link.className = 'about-commit';
    link.href = `https://github.com/garybowers/bootimus/commit/${build.commit}`;
    link.target = '_blank';
    link.rel = 'noopener noreferrer';
    link.textContent = build.commit.slice(0, 7);
    const hint = document.createElement('span');
    hint.className = 'visually-hidden';
    hint.textContent = ` ${t('about.new_tab')}`;
    link.append(hint);
    const time = new Date(build.commit_time);
    return Number.isNaN(time.getTime()) ? [link] : [link, time.toLocaleDateString(currentLanguage(), { dateStyle: 'medium' })];
}

function renderAbout(info) {
    const rows = [
        ['server.field.version', aboutVersionParts(info)],
        ['about.build', aboutBuildParts(info.build)],
        ['about.platform', [aboutPlatform(info)]],
        ['about.database', [info.database]],
        ['server.field.uptime', [info.system_stats?.uptime]],
    ];
    document.getElementById('about-details').replaceChildren(...rows.flatMap(([key, value]) => {
        const parts = value.filter(Boolean);
        if (!parts.length) return [];
        const term = document.createElement('dt');
        term.textContent = t(key);
        const detail = document.createElement('dd');
        detail.append(...parts);
        return [term, detail];
    }));
    document.getElementById('about-features').replaceChildren(...ABOUT_FEATURES.map(([key, field]) => {
        const state = aboutFeatureState(info.configuration?.[field]);
        const item = document.createElement('li');
        item.className = `about-feature about-feature-${state}`;
        const label = document.createElement('span');
        label.textContent = `${t(`about.feature.${key}`)}: ${t(`about.state.${state}`)}`;
        item.append(label);
        return item;
    }));
    const notes = 'https://github.com/garybowers/bootimus/releases';
    document.getElementById('about-release-notes').href = info.build?.release ? `${notes}/tag/v${encodeURIComponent(info.version)}` : notes;
}

function aboutDetailsText(info) {
    const build = info.build || {};
    const commit = build.commit ? `${build.commit}${build.modified ? ' with local changes' : ''}` : 'unknown';
    const features = ABOUT_FEATURES.map(([, field, name]) => {
        const state = aboutFeatureState(info.configuration?.[field]);
        return `${name} ${state === 'problem' ? 'not working' : state}`;
    });
    return [
        `Bootimus: ${info.version}`,
        `Commit: ${commit}`,
        `Platform: ${aboutPlatform(info)}`,
        `Go: ${build.go_version || 'unknown'}`,
        `Database: ${info.database || 'none'}`,
        `Features: ${features.join(', ')}`,
    ].join('\n');
}

async function copyAboutDetails() {
    if (!aboutInfo) return;
    try {
        await copyText(aboutDetailsText(aboutInfo));
        showNotification(t('about.copied'), 'success');
    } catch (err) {
        showNotification(t('about.copy_failed'), 'error');
    }
}

async function showAbout() {
    showModal('about-modal');
    await Promise.all([loadAboutDetails(), loadAboutSponsors()]);
}

function showAboutMessage(text) {
    const message = document.createElement('dd');
    message.className = 'about-message';
    message.textContent = text;
    document.getElementById('about-details').replaceChildren(message);
}

async function loadAboutDetails() {
    const copy = document.getElementById('about-copy');
    copy.disabled = !aboutInfo;
    if (aboutInfo) renderAbout(aboutInfo);
    else showAboutMessage(t('common.loading'));
    try {
        const response = await authFetch(`${API_BASE}/server-info`);
        const result = await response.json();
        if (!result.success) throw new Error(result.error);
        aboutInfo = result.data;
        renderAbout(aboutInfo);
        copy.disabled = false;
    } catch (err) {
        console.warn('Failed to load the server details:', err);
        if (!aboutInfo) showAboutMessage(t('about.unavailable'));
    }
}

async function loadAboutSponsors() {
    const section = document.getElementById('about-sponsors');
    try {
        const res = await fetch('/sponsors/sponsors.json');
        if (!res.ok) return;
        const { sponsors } = await res.json();
        const today = new Date().toISOString().slice(0, 10);
        const current = sponsors.filter(s => s.show.includes('app') && (!s.until || s.until >= today));
        document.getElementById('about-sponsors-list').replaceChildren(...current.map(sponsorElement));
        section.hidden = current.length === 0;
    } catch (err) {
        console.warn('Failed to load sponsors:', err);
    }
}

function sponsorElement(sponsor) {
    const linked = (sponsor.url || '').startsWith('https://');
    const el = document.createElement(linked ? 'a' : 'span');
    el.className = 'sponsor';
    if (linked) {
        el.href = sponsor.url;
        el.target = '_blank';
        el.rel = 'sponsored noopener noreferrer';
    }
    if (sponsor.logo) {
        const img = document.createElement('img');
        img.src = '/sponsors/' + encodeURIComponent(sponsor.logo);
        img.alt = sponsor.name;
        el.classList.add('has-logo');
        el.append(img);
    } else {
        el.textContent = sponsor.name;
    }
    return el;
}
