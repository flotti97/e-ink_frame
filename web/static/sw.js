// Takes the Images a phone shares with the installed app. It keeps them in a
// cache and opens the gallery, whose script renders and uploads them like
// Images chosen there. Everything else goes to the Frame as usual. Without
// this worker the Frame answers /share itself.
oninstall = () => skipWaiting();
onactivate = (ev) => ev.waitUntil(clients.claim());

onfetch = (ev) => {
  if (ev.request.method === "POST" && new URL(ev.request.url).pathname === "/share") {
    ev.respondWith(keep(ev.request));
  }
};

async function keep(request) {
  try {
    const files = (await request.formData()).getAll("images").filter((file) => file.size > 0);
    const cache = await caches.open("shared");
    await Promise.all(files.map((file) => cache.put(`/shared/${crypto.randomUUID()}`, new Response(file, {
      headers: { "Content-Type": file.type, "X-Name": encodeURIComponent(file.name) },
    }))));
    return Response.redirect("/?shared", 303);
  } catch {
    return Response.redirect("/?shared=failed", 303);
  }
}
