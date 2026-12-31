document.querySelectorAll('.directory-search').forEach(form => {
    const results = form.nextElementSibling;
    let controller;
    async function load(page = 1, locate = false) {
        controller?.abort();
        controller = new AbortController();
        const params = new URLSearchParams(new FormData(form));
        params.set('page', page);
        results.textContent = '正在加载目录…';
        try {
            const response = await window.axios.get(form.action, { params, signal: controller.signal });
            results.innerHTML = response.data;
            if (locate) results.querySelector('.current')?.scrollIntoView({ block: 'center' });
            else form.scrollIntoView({ block: 'nearest' });
        } catch (error) {
            if (!window.axios.isCancel(error)) results.textContent = '目录加载失败，请重新查找';
        }
    }
    document.querySelectorAll('[data-modal="directory"]').forEach(button => button.addEventListener('click', () => {
        form.reset();
        load(form.dataset.page, true);
    }));
    form.addEventListener('submit', event => { event.preventDefault(); load(); });
    form.elements.reverse.addEventListener('change', () => load());
    results.addEventListener('click', event => {
        const a = event.target.closest('.pages a');
        if (!a) return;
        event.preventDefault();
        load(new URL(a.href).searchParams.get('page'));
    });
});

document.querySelectorAll('[data-suggest]').forEach(panel => {
    const input = panel.closest('dialog, .searchbox').querySelector('input[name=q]');
    let timer;
    input.addEventListener('input', () => {
        clearTimeout(timer);
        panel.replaceChildren();
        const q = input.value;
        if (!q.trim()) return;
        timer = setTimeout(async () => {
            try {
                const { data } = await window.axios.get(panel.dataset.suggest, { params: new URLSearchParams(new FormData(input.form)) });
                if (q !== input.value) return;
                panel.replaceChildren(...data.map(book => {
                    const link = document.createElement('a');
                    link.href = book.url;
                    link.textContent = book.name;
                    return link;
                }));
            } catch { /* 联想失败时保留常规搜索。 */ }
        }, 250);
    });
});

document.querySelectorAll('[data-remote]').forEach(async panel => {
    try {
        const {data} = await window.axios.get(panel.dataset.remote, {timeout: 18000});
        panel.textContent = data.error || (data.books.length ? '' : '未找到相关作品');
        if (data.checked) {
            const checked = document.createElement('small');
            checked.className = 'facts';
            checked.textContent = '　查询于 ' + data.checked + '　';
            panel.append(checked);
        }
        data.books?.forEach(book => {
            const a = document.createElement('a');
            a.href = book.url;
            a.textContent = book.name;
            a.className = 'text-button';
            panel.append(a, '　');
        });
    } catch { panel.textContent = '暂时无法连接，其他结果仍可使用'; }
});

const readerPage = document.querySelector('[data-pulse]');
if (readerPage) {
    let active = Date.now();
    for (const name of ['scroll', 'pointerdown', 'keydown']) {
        window.addEventListener(name, () => { active = Date.now(); }, { passive: true });
    }
    let speaking = false;
    setInterval(() => {
        if (!document.hidden && (speaking || Date.now() - active < 90000)) {
            window.axios.post(readerPage.dataset.pulse).catch(() => {});
        }
    }, 30000);
    const synth = window.speechSynthesis;
    const speech = document.getElementById('speech');
    if (!synth || !window.SpeechSynthesisUtterance) {
        speech.textContent = '当前浏览器不支持朗读。';
    } else {
        const pause = document.getElementById('pause');
        const status = document.getElementById('voice-status');
        let generation = 0;
        let timer;
        function stop() {
            generation++;
            speaking = false;
            clearTimeout(timer);
            synth.cancel();
            pause.textContent = '暂停';
            status.textContent = '已停止';
        }
        document.getElementById('stop').onclick = stop;
        window.addEventListener('pagehide', stop);
        pause.onclick = () => {
            if (synth.paused) {
                synth.resume();
                speaking = true;
                pause.textContent = '暂停';
            } else if (synth.speaking) {
                synth.pause();
                speaking = false;
                pause.textContent = '继续';
            }
        };
        document.getElementById('play').onclick = () => {
            stop();
            const token = generation;
            const minutes = Number(document.getElementById('sleep').value);
            if (minutes) timer = setTimeout(stop, minutes * 60000);
            const parts = Array.from(document.querySelectorAll('.prose p')).filter(p => p.getBoundingClientRect().bottom > 65);
            const queue = parts.flatMap(p => (p.textContent.match(/.{1,130}[。！？；，,.!?]|.{1,130}/gu) || []).map(text => ({text,p})));
            let index = 0;
            function next() {
                if (generation !== token) return;
                if (index >= queue.length) return stop();
                const {text,p} = queue[index++];
                const line = new SpeechSynthesisUtterance(text);
                line.lang = 'zh-CN';
                line.rate = Number(document.getElementById('speed').value);
                line.onend = next;
                line.onerror = () => {
                    if (generation === token) {
                        stop();
                        status.textContent = '朗读失败，请检查设备的中文语音。';
                    }
                };
                if (p.getBoundingClientRect().top > innerHeight * 0.8) p.scrollIntoView({block: 'center'});
                status.textContent = '正在朗读 · ' + index + ' / ' + queue.length;
                speaking = true;
                synth.speak(line);
            }
            next();
        };
    }
}

const scanProgress = document.querySelector('[data-scan-progress]');
if (scanProgress) {
    const refresh = async () => {
        try {
            if (!document.hidden && !scanProgress.contains(document.activeElement)) {
                const response = await fetch('/manage/progress' + location.search);
                if (response.status === 403) return;
                if (response.ok && !response.redirected && !scanProgress.contains(document.activeElement)) {
                    scanProgress.innerHTML = await response.text();
                }
            }
        } catch {
            // 断网时保留上次进度，下一轮重新请求。
        }
        setTimeout(refresh, 5000);
    };
    setTimeout(refresh, 5000);
}
