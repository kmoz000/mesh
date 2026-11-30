export default {
  async fetch(request, env) {
    const url = new URL(request.url);

    if (url.hostname === "wmesh.wantastic.app") {
      url.hostname = "aiwifimesh.wantastic.app";
      return Response.redirect(url.toString(), 308);
    }

    if (request.method === "POST" && url.pathname === "/api/inquiry") {
      return handleInquiry(request, env);
    }

    return env.ASSETS.fetch(request);
  },
};

async function handleInquiry(request, env) {
  const cors = {
    "Content-Type": "application/json",
    "Access-Control-Allow-Origin": "https://aiwifimesh.wantastic.app",
  };

  try {
    const data = await request.json();
    const { name, email, company, type, message } = data;

    if (!name || !email || !type) {
      return new Response(
        JSON.stringify({ error: "Name, email, and inquiry type are required." }),
        { status: 400, headers: cors },
      );
    }

    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) {
      return new Response(
        JSON.stringify({ error: "A valid email address is required." }),
        { status: 400, headers: cors },
      );
    }

    const id = crypto.randomUUID();
    const ts = new Date().toISOString();
    const entry = { id, name, email, company: company || "", type, message: message || "", timestamp: ts };

    await env.INQUIRIES.put(`inquiry:${id}`, JSON.stringify(entry), {
      metadata: { name, email, type, timestamp: ts },
    });

    return new Response(JSON.stringify({ success: true }), {
      status: 200,
      headers: cors,
    });
  } catch {
    return new Response(
      JSON.stringify({ error: "Failed to process inquiry." }),
      { status: 500, headers: cors },
    );
  }
}
