import { useCallback, useEffect, useState, type FormEvent } from "react";

type Session = { email: string };
type DocumentStatus = "queued" | "processing" | "indexed" | "failed";
type DocumentRecord = {
  id: string;
  filename: string;
  status: DocumentStatus;
  chunk_count: number;
  updated_at: string;
  error?: string;
};
type Citation = {
  document_id: string;
  filename: string;
  chunk_index: number;
};
type Answer = {
  answer: string;
  citations: Citation[];
};
type DocumentList = { documents: DocumentRecord[] };

class APIError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
    this.name = "APIError";
  }
}

async function requestJSON<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(`/api${path}`, {
    ...init,
    credentials: "same-origin",
  });
  if (!response.ok) {
    const message = (await response.text()).trim();
    throw new APIError(message || `Request failed (${response.status})`, response.status);
  }
  return (await response.json()) as T;
}

function App() {
  const [session, setSession] = useState<Session | null>(null);
  const [checkingSession, setCheckingSession] = useState(true);
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [loginError, setLoginError] = useState("");
  const [documents, setDocuments] = useState<DocumentRecord[]>([]);
  const [documentsError, setDocumentsError] = useState("");
  const [uploading, setUploading] = useState(false);
  const [query, setQuery] = useState("");
  const [answer, setAnswer] = useState<Answer | null>(null);
  const [asking, setAsking] = useState(false);
  const [answerError, setAnswerError] = useState("");

  const refreshDocuments = useCallback(async () => {
    try {
      const result = await requestJSON<DocumentList>("/documents?limit=100");
      setDocuments(result.documents);
      setDocumentsError("");
    } catch (error) {
      if (error instanceof APIError && error.status === 401) {
        setSession(null);
        return;
      }
      setDocumentsError(errorMessage(error));
    }
  }, []);

  useEffect(() => {
    let active = true;
    requestJSON<Session>("/auth/session")
      .then((current) => {
        if (active) setSession(current);
      })
      .catch((error: unknown) => {
        if (!(error instanceof APIError && error.status === 401) && active) {
          setLoginError(errorMessage(error));
        }
      })
      .finally(() => {
        if (active) setCheckingSession(false);
      });
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => {
    if (!session) return;
    void refreshDocuments();
    const timer = window.setInterval(() => void refreshDocuments(), 4000);
    return () => window.clearInterval(timer);
  }, [session, refreshDocuments]);

  async function handleLogin(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setLoginError("");
    try {
      const current = await requestJSON<Session>("/auth/session", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ email, password }),
      });
      setLoginError("");
      setSession(current);
      setPassword("");
    } catch (error) {
      setLoginError(errorMessage(error));
    }
  }

  async function handleLogout() {
    try {
      const response = await fetch("/api/auth/session", {
        method: "DELETE",
        credentials: "same-origin",
      });
      if (!response.ok) {
        throw new APIError((await response.text()).trim() || "Could not log out", response.status);
      }
      setSession(null);
      setLoginError("");
      setDocuments([]);
      setAnswer(null);
      setQuery("");
    } catch (error) {
      setLoginError(errorMessage(error));
    }
  }

  async function handleUpload(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const fileInput = form.elements.namedItem("file");
    if (!(fileInput instanceof HTMLInputElement) || !fileInput.files?.[0]) {
      setDocumentsError("Choose a PDF, TXT, or Markdown file first.");
      return;
    }
    setUploading(true);
    setDocumentsError("");
    try {
      const body = new FormData();
      body.append("file", fileInput.files[0]);
      await requestJSON<{ document_id: string }>("/documents", { method: "POST", body });
      form.reset();
      await refreshDocuments();
    } catch (error) {
      if (error instanceof APIError && error.status === 401) {
        setSession(null);
      } else {
        setDocumentsError(errorMessage(error));
      }
    } finally {
      setUploading(false);
    }
  }

  async function handleAsk(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmedQuery = query.trim();
    if (!trimmedQuery) return;
    setAsking(true);
    setAnswerError("");
    setAnswer(null);
    try {
      const result = await requestJSON<Answer>("/answer", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ query: trimmedQuery, limit: 5 }),
      });
      setAnswer(result);
    } catch (error) {
      if (error instanceof APIError && error.status === 401) {
        setSession(null);
      } else {
        setAnswerError(errorMessage(error));
      }
    } finally {
      setAsking(false);
    }
  }

  if (checkingSession) {
    return <main className="loading-screen">Connecting to your workspace…</main>;
  }

  if (!session) {
    return (
      <main className="login-screen">
        <section className="login-card">
          <div className="brand-mark">R</div>
          <p className="eyebrow">LOCAL DOCUMENT WORKSPACE</p>
          <h1>Welcome back</h1>
          <p className="muted">Sign in to search your indexed documents and ask grounded questions.</p>
          <form className="login-form" onSubmit={handleLogin}>
            <label htmlFor="email">Email</label>
            <input
              id="email"
              type="email"
              autoComplete="username"
              value={email}
              onChange={(event) => setEmail(event.target.value)}
              required
            />
            <label htmlFor="password">Password</label>
            <input
              id="password"
              type="password"
              autoComplete="current-password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              required
            />
            {loginError && <p className="error-message" role="alert">{loginError}</p>}
            <button className="primary-button full-width" type="submit">Sign in</button>
          </form>
          <p className="login-note">Local POC · account is created from the API container</p>
        </section>
      </main>
    );
  }

  const indexedCount = documents.filter((document) => document.status === "indexed").length;
  const processingCount = documents.filter(
    (document) => document.status === "queued" || document.status === "processing",
  ).length;

  return (
    <main className="workspace">
      <aside className="sidebar">
        <div className="sidebar-brand">
          <div className="brand-mark small">R</div>
          <div>
            <strong>RAG System</strong>
            <span>Document workspace</span>
          </div>
        </div>
        <div className="library-heading">
          <div>
            <p className="eyebrow">YOUR LIBRARY</p>
            <h2>Documents</h2>
          </div>
          <span className="count-badge">{documents.length}</span>
        </div>
        <form className="upload-form" onSubmit={handleUpload}>
          <label className="file-picker">
            <span className="upload-plus">+</span>
            <span>Choose a document</span>
            <input name="file" type="file" accept=".pdf,.txt,.md,text/plain,application/pdf" />
          </label>
          <button className="primary-button full-width" type="submit" disabled={uploading}>
            {uploading ? "Uploading…" : "Upload document"}
          </button>
          <p className="help-text">PDF, TXT, or Markdown · up to 25 MB</p>
        </form>
        {documentsError && <p className="error-message sidebar-error" role="alert">{documentsError}</p>}
        <div className="document-list">
          {documents.length === 0 ? (
            <div className="empty-documents">
              <span className="empty-icon">▤</span>
              <p>Your library is empty.</p>
              <span>Upload a document to get started.</span>
            </div>
          ) : documents.map((document) => (
            <article className="document-row" key={document.id}>
              <span className={`file-icon ${document.filename.toLowerCase().endsWith(".pdf") ? "pdf" : ""}`}>
                {document.filename.toLowerCase().endsWith(".pdf") ? "PDF" : "TXT"}
              </span>
              <div className="document-info">
                <strong title={document.filename}>{document.filename}</strong>
                <span>{document.status === "indexed" ? `${document.chunk_count} passages` : document.status}</span>
                {document.status === "failed" && document.error && (
                  <span className="document-error" title={document.error}>Ingestion failed</span>
                )}
              </div>
              <span className={`status-dot ${document.status}`} title={document.status} />
            </article>
          ))}
        </div>
        <div className="sidebar-footer">
          <div className="workspace-stats">
            <span>{indexedCount} indexed</span>
            <span>{processingCount} processing</span>
          </div>
          <div className="account-row">
            <div className="avatar">{session.email.charAt(0).toUpperCase()}</div>
            <span className="account-email" title={session.email}>{session.email}</span>
            <button className="text-button" type="button" onClick={() => void handleLogout()}>Sign out</button>
          </div>
        </div>
      </aside>

      <section className="main-panel">
        <header className="topbar">
          <div>
            <p className="eyebrow">PRIVATE KNOWLEDGE, CLEAR ANSWERS</p>
            <h1>Ask your documents</h1>
          </div>
          <span className="model-pill"><span /> Local model</span>
        </header>
        {loginError && <p className="error-message session-error" role="alert">{loginError}</p>}

        <div className="conversation">
          {!answer && !asking && (
            <div className="welcome-panel">
              <div className="sparkle">✳</div>
              <p className="eyebrow">DOCUMENT Q&amp;A</p>
              <h2>What would you like to know?</h2>
              <p>Ask a question about your indexed files. Answers include references to their source passages.</p>
              {documents.length === 0 && (
                <div className="tip-card">
                  <strong>Start by adding a document</strong>
                  <span>Your files are processed locally and become searchable when indexing finishes.</span>
                </div>
              )}
            </div>
          )}
          {asking && (
            <div className="answer-card loading-answer" aria-live="polite">
              <span className="spinner" />
              <span>Searching your documents and preparing an answer…</span>
            </div>
          )}
          {answerError && <p className="error-message answer-error" role="alert">{answerError}</p>}
          {answer && (
            <article className="answer-card">
              <p className="eyebrow">ANSWER</p>
              <div className="answer-text">{answer.answer}</div>
              {answer.citations.length > 0 ? (
                <div className="citations">
                  <p className="eyebrow">SOURCES</p>
                  {answer.citations.map((citation, index) => (
                    <div className="citation-row" key={`${citation.document_id}-${citation.chunk_index}-${index}`}>
                      <span className="citation-number">{index + 1}</span>
                      <span>{citation.filename}</span>
                      <span className="chunk-label">Passage {citation.chunk_index + 1}</span>
                    </div>
                  ))}
                </div>
              ) : (
                <p className="abstention-note">No source passages were cited for this answer.</p>
              )}
            </article>
          )}
        </div>

        <form className="question-form" onSubmit={handleAsk}>
          <label className="visually-hidden" htmlFor="question">Ask a question about your documents</label>
          <textarea
            id="question"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder="Ask a question about your documents…"
            rows={2}
            maxLength={2000}
          />
          <div className="question-footer">
            <span>Answers are generated from retrieved passages. Verify important details in the sources.</span>
            <button className="primary-button ask-button" type="submit" disabled={asking || !query.trim()}>
              {asking ? "Thinking…" : "Ask question"}
              <span aria-hidden="true">→</span>
            </button>
          </div>
        </form>
        <footer className="main-footer">Local proof of concept · review cited passages for important decisions</footer>
      </section>
    </main>
  );
}

function errorMessage(error: unknown): string {
  if (error instanceof Error) return error.message;
  return "An unexpected error occurred.";
}

export default App;
