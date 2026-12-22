// 界面只展示调用方传入的数据。请求、轮询和响应处理由下方的接口接入代码负责。
const archiveForm = document.querySelector("#archive-form");
const videoInput = document.querySelector("#video-url");
const submitBtn = document.querySelector("#submit-btn");
const refreshBtn = document.querySelector("#refresh-btn");
const videoList = document.querySelector("#video-list");
const listError = document.querySelector("#list-error");
const emptyState = document.querySelector("#empty");
const videoCount = document.querySelector("#count");
const cardContent = document.querySelector("#card-content");
const message = document.querySelector("#message");
const playerSection = document.querySelector("#player-section");
const player = document.querySelector("#player");
const closeBtn = document.querySelector("#close-player");
const mediaError = document.querySelector("#media-error");
const theme = document.querySelector("#theme");

const statusLabels = new Map([
    ["queued", "排队中"],
    ["downloading", "下载中"],
    ["uploading", "上传中"],
    ["ready", "可播放"],
    ["failed", "归档失败"],
]);

theme.addEventListener("click", () => {
    const dark = document.documentElement.classList.toggle("dark");
    theme.setAttribute("aria-pressed", String(dark));
});

const viewButtons = document.querySelectorAll("[data-view]");
for (const button of viewButtons) {
    button.addEventListener("click", () => {
        videoList.classList.toggle("rows", button.dataset.view === "rows");
        for (const option of viewButtons) {
            option.setAttribute("aria-pressed", String(option === button));
        }
    });
}

function showMessage(text, isError = false) {
    message.textContent = text;
    message.classList.toggle("error", isError);
    message.hidden = !text;
}

function createCard(video) {
    const ready = video.status === "ready";
    const card = document.createElement(ready ? "button" : "article");
    if (ready) card.type = "button";
    card.className = "video-card";
    card.dataset.id = String(video.id);
    if (statusLabels.has(video.status)) card.classList.add(video.status);
    card.append(cardContent.content.cloneNode(true));

    const title = video.title || video.source_url;
    const heading = card.querySelector(".video-title");
    heading.textContent = title;
    heading.title = title;
    card.querySelector(".status").textContent = statusLabels.get(video.status) ?? "未知状态";

    const date = new Date(video.created_at);
    const meta = [];
    if (URL.canParse(video.source_url)) meta.push(new URL(video.source_url).hostname);
    if (!Number.isNaN(date.getTime())) meta.push(date.toLocaleDateString("zh-CN"));
    card.querySelector(".video-meta").textContent = meta.join(" · ");

    if (ready && video.cover_url) {
        const image = new Image();
        image.alt = "";
        image.loading = "lazy";
        image.addEventListener("error", () => image.remove(), { once: true });
        image.src = video.cover_url;
        card.querySelector(".video-cover").prepend(image);
    }

    if (video.status === "failed" && video.error_message) {
        const error = card.querySelector(".video-error");
        error.textContent = video.error_message;
        error.setAttribute("role", "region");
        error.setAttribute("aria-label", "归档失败原因");
        error.hidden = false;
    }
    return card;
}

function showListError(text) {
    listError.textContent = text;
    listError.hidden = false;
    emptyState.hidden = true;
    videoCount.hidden = !videoList.childElementCount;
}

function renderVideos(videos) {
    const focused = document.activeElement;
    const focusID = focused.closest(".video-card")?.dataset.id;
    const errorScroll = focused.classList.contains("video-error") ? focused.scrollTop : null;
    const cards = videos.map(createCard);
    videoList.replaceChildren(...cards);
    listError.hidden = true;
    videoCount.hidden = false;
    videoCount.textContent = String(videos.length);
    emptyState.hidden = videos.length > 0;

    // 列表重绘后保留键盘用户的焦点，不抢占输入框。
    if (focusID) {
        const card = Array.from(videoList.children).find(
            card => card.dataset.id === focusID
        );
        const error = card?.querySelector(".video-error:not([hidden])");
        if (error && errorScroll !== null) {
            error.scrollTop = errorScroll;
            error.focus({ preventScroll: true });
        } else if (card?.matches("button")) {
            card.focus({ preventScroll: true });
        } else {
            (refreshBtn.disabled ? videoInput : refreshBtn).focus({ preventScroll: true });
        }
    }
}

function showPlayer(video) {
    if (video.status !== "ready" || !video.video_url) return;
    playerSection.dataset.id = String(video.id);
    document.querySelector("#player-title").textContent = video.title || video.source_url;
    mediaError.hidden = true;
    playerSection.hidden = false;
    player.src = video.video_url;
    closeBtn.focus({ preventScroll: true });
    playerSection.scrollIntoView({ block: "nearest" });
}



function closePlayer() {
    playVersion++;
    
    player.pause();
    player.removeAttribute("src");
    player.load();
    playerSection.hidden = true;
    const origin = Array.from(videoList.querySelectorAll("button")).find(
        card => card.dataset.id === playerSection.dataset.id
    );
    (origin ?? videoInput).focus();
}

player.addEventListener("error", () => {
    if (player.hasAttribute("src")) mediaError.hidden = false;
});
closeBtn.addEventListener("click", closePlayer);
playerSection.addEventListener("keydown", event => {
    if (event.key === "Escape" && !document.fullscreenElement) closePlayer();
});

let refreshVersion = 0;

async function refreshVideos() {
    const version = ++refreshVersion;

    refreshBtn.disabled = true;

    try {
        const response = await fetch("/api/videos");

        if (!response.ok) {
            throw new Error(`获取视频列表失败（${response.status}）`);
        }

        const videos = await response.json();

        if (version === refreshVersion) {
            renderVideos(videos);
        }
    } catch (error) {
        if (version === refreshVersion) {
            showListError(error.message);
        }
    } finally {
        if (version === refreshVersion) {
            refreshBtn.disabled = false;
        }
    }
}

// 每 3 秒自动刷新视频列表
setInterval(() => {
    if (refreshBtn.disabled) {
        return;
    }

    refreshVideos();
}, 3000);


async function submitVideo(event) {
    event.preventDefault();

    const url = videoInput.value.trim();

    if (!url) {
        showMessage("请输入视频链接", true);
        return;
    }

    submitBtn.disabled = true;
    videoInput.readOnly = true;
    showMessage("");

    try {
        const response = await fetch("/api/videos", {
            method: "POST",
            headers: {
                "Content-Type": "application/json",
            },
            body: JSON.stringify({ url }),
        });

        if (!response.ok) {
            const data = await response.json();
            throw new Error(data.error || "提交失败");
        }

        videoInput.value = "";
        showMessage("已加入归档队列");

        await refreshVideos();
    } catch (error) {
        showMessage(error.message, true);
    } finally {
        submitBtn.disabled = false;
        videoInput.readOnly = false;
    }
}

let playVersion = 0;

async function playVideo(id) {
    const version = ++playVersion;

    try {
        const response = await fetch(`/api/videos/${id}`);

        if (!response.ok) {
            throw new Error(`获取视频详情失败（${response.status}）`);
        }

        const video = await response.json();

        if (version !== playVersion) {
            return;
        }

        if (video.status !== "ready" || !video.video_url) {
            showMessage("视频尚未就绪，暂时无法播放", true);
            return;
        }

        showMessage("");
        showPlayer(video);
    } catch (error) {
        if (version === playVersion) {
            showMessage(error.message, true);
        }
    }
}

archiveForm.addEventListener("submit", submitVideo);
refreshBtn.addEventListener("click", refreshVideos);
videoList.addEventListener("click", (event) => {
    const card = event.target.closest(".video-card.ready");

    if (!card) {
        return;
    }

    playVideo(card.dataset.id);
});

submitBtn.disabled = false;

refreshVideos();