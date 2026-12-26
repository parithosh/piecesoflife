/**
 * Published issue views.
 *
 * An issue opens on its cover (page -1). From there it shows one question at
 * a time, kept in ?q=N, or everything at once. Wires the contents list,
 * progress segments, dot pager, bottom previous/next cards, and arrow keys.
 */

(function() {
    const root = document.getElementById('issue-root');
    if (!root) return;

    const questions = Array.from(root.querySelectorAll('.published-question'));
    if (!questions.length) return;

    const progressLinks = Array.from(root.querySelectorAll('.published-progress-segment'));
    const dotLinks = Array.from(root.querySelectorAll('.published-dot'));
    const positionLabel = root.querySelector('[data-question-position]');
    const compactLabel = root.querySelector('[data-question-position-compact]');
    const dotPager = root.querySelector('.published-dot-pager');
    const prevLink = root.querySelector('[data-pager-prev]');
    const nextLink = root.querySelector('[data-pager-next]');
    const prevTitle = root.querySelector('[data-pager-prev-title]');
    const nextTitle = root.querySelector('[data-pager-next-title]');
    const modeToggle = root.querySelector('[data-mode-toggle]');
    const modeButtons = Array.from(root.querySelectorAll('[data-read-mode]'));

    const MODE_KEY = 'pol-read-mode';
    let mode = 'paged';
    try {
        if (localStorage.getItem(MODE_KEY) === 'scroll') mode = 'scroll';
    } catch {}

    let current = clamp(parseQuestionParam() - 1);

    function parseQuestionParam() {
        const q = Number(new URLSearchParams(window.location.search).get('q'));
        return Number.isFinite(q) && q > 0 ? Math.floor(q) : 0;
    }

    function clamp(index) {
        return Math.max(-1, Math.min(index, questions.length - 1));
    }

    function questionURL(index) {
        const url = new URL(window.location.href);
        if (index < 0) url.searchParams.delete('q');
        else url.searchParams.set('q', String(index + 1));
        return `${url.pathname}${url.search}${url.hash}`;
    }

    function titleFor(index) {
        return questions[index]?.dataset.questionTitle || '';
    }

    function shortTitle(text) {
        const clean = String(text || '').trim();
        return clean.length > 34 ? `${clean.slice(0, 31).trim()}...` : clean;
    }

    function applyMode(next) {
        mode = next === 'scroll' ? 'scroll' : 'paged';
        root.classList.toggle('is-scroll', mode === 'scroll');
        modeButtons.forEach(btn => {
            const active = btn.dataset.readMode === mode;
            btn.classList.toggle('is-active', active);
            btn.setAttribute('aria-pressed', active ? 'true' : 'false');
        });

        if (mode === 'scroll') {
            questions.forEach(section => { section.hidden = false; });
        } else {
            setCurrent(current, { replace: true });
        }

        try { localStorage.setItem(MODE_KEY, mode); } catch {}
    }

    function scrollToQuestion(index) {
        const section = questions[clamp(index)];
        if (!section) {
            window.scrollTo({ top: 0 });
            return;
        }
        section.scrollIntoView({ block: 'start' });
        section.querySelector('.published-question-title')?.focus?.({ preventScroll: true });
    }

    // Photos outside the current question load lazily, so the question being
    // read loads first. Preload the next one so turning the page is instant.
    function preload(section) {
        section?.querySelectorAll('img[loading="lazy"]').forEach(img => { img.loading = 'eager'; });
    }

    function setCurrent(index, opts = {}) {
        current = clamp(index);
        root.classList.toggle('is-cover', current < 0);

        if (mode !== 'scroll') {
            questions.forEach((section, i) => {
                section.hidden = i !== current;
            });
            preload(questions[current + 1]);
        }

        [...progressLinks, ...dotLinks].forEach(link => {
            const i = Number(link.dataset.questionTarget);
            link.classList.toggle('is-past', i < current);
            link.classList.toggle('is-current', i === current);
            link.classList.toggle('is-upcoming', i > current);
            if (i === current) {
                link.setAttribute('aria-current', 'step');
            } else {
                link.removeAttribute('aria-current');
            }
            link.href = questionURL(i);
        });

        const cur = questions[current];
        let posLabel = `Question ${Math.max(current, 0) + 1} of ${questions.length}`;
        if (cur?.hasAttribute('data-diary-page')) {
            posLabel = `From the notebooks · ${current + 1} of ${questions.length}`;
        } else if (cur?.hasAttribute('data-peoples-choice-page')) {
            posLabel = `The hot seat · ${current + 1} of ${questions.length}`;
        } else if (cur?.hasAttribute('data-dump-page')) {
            posLabel = `The dump · ${current + 1} of ${questions.length}`;
        }
        if (positionLabel) {
            positionLabel.textContent = posLabel;
        }
        if (compactLabel) {
            compactLabel.textContent = `${Math.max(current, 0) + 1} / ${questions.length}`;
        }
        if (dotPager) {
            dotPager.dataset.currentLabel = posLabel;
        }

        updatePagerCard(prevLink, current - 1, prevTitle, 'Previous question', current > 0);
        updatePagerCard(nextLink, current + 1, nextTitle, 'Next question', current < questions.length - 1);

        if (nextLink && current === questions.length - 1) {
            nextLink.href = '/issues';
            nextLink.classList.remove('is-disabled');
            nextLink.classList.add('is-finish');
            nextLink.removeAttribute('aria-disabled');
            nextLink.setAttribute('aria-label', 'Back to all issues');
            nextLink.querySelector('.published-pager-kicker').textContent = 'Finish';
            if (nextTitle) nextTitle.textContent = 'Back to all issues';
        } else if (nextLink) {
            nextLink.classList.remove('is-finish');
            nextLink.querySelector('.published-pager-kicker').textContent = 'Next';
        }

        if (opts.push) {
            window.history.pushState({ q: current + 1 }, '', questionURL(current));
        } else if (opts.replace) {
            window.history.replaceState({ q: current + 1 }, '', questionURL(current));
        }

        if (opts.focus) {
            questions[current]?.querySelector('.published-question-title')?.focus?.();
        }
    }

    function updatePagerCard(link, target, titleEl, label, enabled) {
        if (!link) return;

        if (!enabled) {
            link.classList.add('is-disabled');
            link.setAttribute('aria-disabled', 'true');
            link.removeAttribute('href');
            if (titleEl) titleEl.textContent = '';
            return;
        }

        link.classList.remove('is-disabled');
        link.removeAttribute('aria-disabled');
        link.href = questionURL(target);
        link.setAttribute('aria-label', `${label}: ${titleFor(target)}`);
        if (titleEl) titleEl.textContent = shortTitle(titleFor(target));
    }

    function go(index) {
        setCurrent(index, { push: true });
        window.scrollTo({ top: 0 });
    }

    root.addEventListener('click', ev => {
        const modeBtn = ev.target.closest('[data-read-mode]');
        if (modeBtn) {
            if (modeBtn.dataset.readMode === mode) return;
            if (modeBtn.dataset.readMode === 'paged') current = -1;
            applyMode(modeBtn.dataset.readMode);
            window.scrollTo({ top: 0 });
            return;
        }

        if (ev.target.closest('[data-to-cover]')) {
            ev.preventDefault();
            go(-1);
            return;
        }

        const link = ev.target.closest('[data-question-target]');
        if (link) {
            ev.preventDefault();
            if (mode === 'scroll') {
                scrollToQuestion(Number(link.dataset.questionTarget));
            } else {
                go(Number(link.dataset.questionTarget));
            }
            return;
        }

        const pager = ev.target.closest('[data-pager-prev], [data-pager-next]');
        if (!pager || pager.getAttribute('aria-disabled') === 'true') {
            if (pager) ev.preventDefault();
            return;
        }

        if (pager.dataset.pagerPrev !== undefined) {
            ev.preventDefault();
            go(current - 1);
            return;
        }

        if (pager.dataset.pagerNext !== undefined && current < questions.length - 1) {
            ev.preventDefault();
            go(current + 1);
        }
    });

    window.addEventListener('popstate', () => {
        if (mode === 'scroll') {
            scrollToQuestion(parseQuestionParam() - 1);
            return;
        }
        setCurrent(clamp(parseQuestionParam() - 1), { focus: true });
    });

    document.addEventListener('keydown', ev => {
        if (mode === 'scroll') return;

        const active = document.activeElement;
        const editing = active && ['INPUT', 'TEXTAREA', 'SELECT'].includes(active.tagName);
        if (editing || ev.metaKey || ev.ctrlKey || ev.altKey) return;

        if (ev.key === 'ArrowLeft' && current >= 0) {
            ev.preventDefault();
            go(current - 1);
        } else if (ev.key === 'ArrowRight' && current < questions.length - 1) {
            ev.preventDefault();
            go(current + 1);
        }
    });

    if (modeToggle) modeToggle.hidden = false;
    setCurrent(current, { replace: true });
    if (mode === 'scroll') {
        applyMode('scroll');
        if (parseQuestionParam() > 0) scrollToQuestion(parseQuestionParam() - 1);
    } else {
        applyMode('paged');
    }

    // Reading everything at once, the progress follows the scroll: the current
    // question is the last one whose top has passed the upper third.
    let ticking = false;
    window.addEventListener('scroll', () => {
        if (mode !== 'scroll' || ticking) return;
        ticking = true;
        requestAnimationFrame(() => {
            ticking = false;
            const line = window.innerHeight / 3;
            const at = questions.findLastIndex(q => q.getBoundingClientRect().top < line);
            if (at !== current) setCurrent(at);
        });
    }, { passive: true });

    // Once what's on screen has loaded, fetch the rest of the issue's photos
    // in the background, as every photo was before lazy loading, so jumping
    // to any question finds its photos ready.
    const preloadAll = () => questions.forEach(preload);
    if (document.readyState === 'complete') preloadAll();
    else window.addEventListener('load', preloadAll, { once: true });
})();
