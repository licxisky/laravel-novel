import './bootstrap';
import './features';

const root = document.documentElement;
const csrf = document.querySelector('meta[name="csrf-token"]').content;

document.querySelectorAll('.remote-cover img').forEach(image => {
    image.addEventListener('error', () => image.remove());
    if (image.complete && !image.naturalWidth) image.remove();
});

function remember(key, value) {
    try {
        if (value === undefined) return localStorage.getItem(key);
        localStorage.setItem(key, value);
    } catch {
        // 浏览器禁用本地存储时，仍可使用当前页面的设置。
    }
}

function notify(message) {
    document.querySelector('.toast')?.remove();
    const toast = document.createElement('div');
    toast.setAttribute('role', 'status');
    toast.className = 'toast';
    toast.textContent = message;
    document.body.append(toast);
    setTimeout(() => toast.remove(), 2500);
}

const initialNotice = document.querySelector('.toast');
if (initialNotice) setTimeout(() => initialNotice.remove(), 2800);

document.querySelectorAll('[data-theme-switch]').forEach(button => {
    button.addEventListener('click', () => {
        root.dataset.theme = root.dataset.theme === 'dark' ? 'light' : 'dark';
        remember('shuyue-theme', root.dataset.theme);
    });
});

document.querySelectorAll('[data-modal]').forEach(button => {
    button.addEventListener('click', () => {
        const dialog = document.getElementById(button.dataset.modal);
        dialog.showModal();
        dialog.querySelector('.current')?.scrollIntoView({ block: 'center' });
    });
});

document.querySelectorAll('dialog').forEach(dialog => {
    dialog.querySelector('[data-close]').addEventListener('click', () => dialog.close());
    dialog.addEventListener('click', event => {
        if (event.target !== dialog) return;
        const box = dialog.getBoundingClientRect();
        if (event.clientX < box.left || event.clientX > box.right || event.clientY < box.top || event.clientY > box.bottom) {
            dialog.close();
        }
    });
    if (dialog.hasAttribute('data-open')) dialog.showModal();
});

const search = document.querySelector('.searchbox');
const panel = search.querySelector('.popover');
search.addEventListener('focusin', () => { panel.hidden = false; });
document.addEventListener('click', event => { panel.hidden = !search.contains(event.target); });
document.addEventListener('keydown', event => {
    if (event.key === 'Escape') panel.hidden = true;
    if (document.querySelector('dialog[open]') || event.target.matches('input,select,textarea') || event.metaKey || event.ctrlKey || event.altKey) return;
    if (event.key === '/') {
        event.preventDefault();
        if (search.offsetWidth) search.querySelector('input').focus();
        else document.getElementById('mobile-search').showModal();
    }
    const direction = { ArrowLeft: 'prev', ArrowRight: 'next' }[event.key];
    if (direction) document.querySelector('.turn a[rel="' + direction + '"]')?.click();
});

const slides = document.querySelectorAll('.scene');
const dots = document.querySelectorAll('[data-slide]');
let active = 0;
function changeSlide(index) {
    active = (index + slides.length) % slides.length;
    slides.forEach((slide, i) => { slide.hidden = i !== active; });
    dots.forEach((dot, i) => dot.setAttribute('aria-pressed', String(i === active)));
}
dots.forEach((dot, i) => dot.addEventListener('click', () => changeSlide(i)));
document.querySelectorAll('[data-step]').forEach(button => {
    button.addEventListener('click', () => changeSlide(active + Number(button.dataset.step)));
});
const hero = document.querySelector('.hero');
if (hero) {
    let start;
    hero.addEventListener('touchstart', e => { start = e.touches[0]; }, { passive: true });
    hero.addEventListener('touchend', e => {
        const end = e.changedTouches[0];
        const distance = start.clientX - end.clientX;
        if (Math.abs(distance) > 55 && Math.abs(distance) > Math.abs(start.clientY - end.clientY)) changeSlide(Math.sign(distance));
    });
}

document.querySelectorAll('.save-book').forEach(form => {
    form.addEventListener('submit', async event => {
        event.preventDefault();
        const button = form.querySelector('button');
        button.disabled = true;
        try {
            const res = await window.axios.post(form.action, new FormData(form));
            const saved = res.data.saved;
            button.querySelector('use').setAttribute('href', saved ? '#i-check' : '#i-add');
            button.lastChild.textContent = saved ? '已在书架' : '加入书架';
            notify(saved ? '已加入书架' : '已移出书架');
        } catch {
            notify('没有保存成功，请刷新后重试');
        } finally {
            button.disabled = false;
        }
    });
});

function setupReader(reader) {
    const indicator = reader.querySelector('.reading-progress');
    const fontValue = document.getElementById('font-value');
    const text = document.querySelector('.prose');
    for (const name of ['size', 'spacing', 'font']) {
        const control = document.getElementById(name);
        const saved = remember('reader-' + name);
        if (saved) control.value = saved;
        function update() {
            const value = control.value;
            if (name === 'size') fontValue.value = value + ' px';
            const css = name === 'font' ? 'var(--' + value + ')' : value + (name === 'size' ? 'px' : '');
            text.style.setProperty('--' + name, css);
        }
        update();
        control.addEventListener('input', () => {
            update();
            remember('reader-' + name, control.value);
        });
    }

    function scrollRange() {
        return Math.max(0, reader.offsetTop + reader.offsetHeight - innerHeight);
    }
    let progress = Number(reader.dataset.progress);
    let lastSaved = progress;
    function save() {
        if (progress === lastSaved) return;
        lastSaved = progress;
        fetch(reader.dataset.save, {
            method: 'POST',
            headers: { 'X-CSRF-TOKEN': csrf, Accept: 'application/json' },
            body: new URLSearchParams({ progress }),
            keepalive: true,
        }).then(response => {
            if (!response.ok) throw new Error();
        }).catch(() => { lastSaved = -1; notify('阅读进度未同步，请检查网络'); });
    }

    indicator.style.width = (progress / 100) + '%';
    if (progress && performance.getEntriesByType('navigation')[0]?.type !== 'back_forward') {
        scrollTo(0, progress / 10000 * scrollRange());
    }
    let timer;
    window.addEventListener('scroll', () => {
        const range = scrollRange();
        if (!range) return;
        progress = Math.max(0, Math.min(10000, Math.round(scrollY / range * 10000)));
        document.getElementById('mark-position').value = progress;
        indicator.style.width = (progress / 100) + '%';
        clearTimeout(timer);
        timer = setTimeout(save, 550);
    }, { passive: true });
    window.addEventListener('pagehide', save);
    if (reader.dataset.preload) {
        fetch(reader.dataset.preload, { method: 'POST', headers: { 'X-CSRF-TOKEN': csrf } }).catch(() => {});
    }
}

const reader = document.querySelector('.read-wrap');
if (reader) setupReader(reader);

const download = document.querySelector('[data-cache]');
if (download) {
    const poll = async () => {
        try {
            const { data } = await window.axios.get(download.dataset.cache);
            if (!data.pending) {
                if (data.remaining) {
                    download.innerText = '缓存中断，刷新页面后可重试';
                } else {
                    location.reload();
                }
                return;
            }
            download.innerText = '正在缓存，剩余 ' + data.remaining + ' 章';
            setTimeout(poll, 3000);
        } catch {
            download.innerText = '暂时无法获取进度，请刷新页面';
        }
    };
    setTimeout(poll, 1500);
}
