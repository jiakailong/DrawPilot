'use client';

import { useCallback, useEffect, useMemo, useState } from 'react';
import { useRouter } from 'next/navigation';
import { authApi } from '@/api/auth';
import { knowledgeApi } from '@/api/knowledge';
import type { DocumentVersionDTO, KnowledgeBaseDTO, KnowledgeEvidenceDTO } from '@/types/api';

const supportedExtensions = ['.pdf', '.docx', '.md', '.markdown'];

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function statusStyle(status: DocumentVersionDTO['status']): string {
  if (status === 'ready') return 'bg-emerald-50 text-emerald-700 border-emerald-200';
  if (status === 'failed') return 'bg-rose-50 text-rose-700 border-rose-200';
  return 'bg-amber-50 text-amber-700 border-amber-200';
}

export default function KnowledgePage() {
  const router = useRouter();
  const [bases, setBases] = useState<KnowledgeBaseDTO[]>([]);
  const [selectedID, setSelectedID] = useState('');
  const [documents, setDocuments] = useState<DocumentVersionDTO[]>([]);
  const [newBaseName, setNewBaseName] = useState('');
  const [file, setFile] = useState<File | null>(null);
  const [consent, setConsent] = useState(false);
  const [query, setQuery] = useState('');
  const [evidence, setEvidence] = useState<KnowledgeEvidenceDTO[]>([]);
  const [noEvidence, setNoEvidence] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [ragUnavailable, setRagUnavailable] = useState(false);

  const selectedBase = useMemo(() => bases.find((base) => base.id === selectedID), [bases, selectedID]);

  const loadBases = useCallback(async () => {
    const loaded = await knowledgeApi.listKnowledgeBases();
    setBases(loaded);
    setSelectedID((current) => current || loaded[0]?.id || '');
  }, []);

  const loadDocuments = useCallback(async (knowledgeBaseID: string) => {
    if (!knowledgeBaseID) {
      setDocuments([]);
      return;
    }
    setDocuments(await knowledgeApi.listDocuments(knowledgeBaseID));
  }, []);

  useEffect(() => {
    const initialize = async () => {
      try {
        await authApi.restore();
      } catch {
        router.replace('/login');
        return;
      }
      try {
        await loadBases();
      } catch (err) {
        setRagUnavailable(true);
        setError(err instanceof Error ? `个人知识库服务暂不可用：${err.message}` : '个人知识库服务暂不可用，请先完成 RAG 配置。');
      }
    };
    void initialize();
  }, [loadBases, router]);

  useEffect(() => { void loadDocuments(selectedID).catch((err: unknown) => setError(err instanceof Error ? err.message : '加载文档失败')); }, [loadDocuments, selectedID]);

  useEffect(() => {
    if (!documents.some((document) => document.status === 'pending' || document.status === 'indexing')) return;
    const timer = window.setInterval(() => { void loadDocuments(selectedID).catch(() => undefined); }, 3000);
    return () => window.clearInterval(timer);
  }, [documents, loadDocuments, selectedID]);

  const createBase = async () => {
    const name = newBaseName.trim();
    if (!name) return;
    setBusy(true); setError('');
    try {
      const created = await knowledgeApi.createKnowledgeBase(name);
      setBases((current) => [created, ...current]);
      setSelectedID(created.id);
      setNewBaseName('');
    } catch (err) {
      setError(err instanceof Error ? err.message : '创建知识库失败');
    } finally { setBusy(false); }
  };

  const upload = async () => {
    if (!selectedID || !file || !consent) return;
    const filename = file.name.toLowerCase();
    if (!supportedExtensions.some((extension) => filename.endsWith(extension))) {
      setError('仅支持 PDF、DOCX、Markdown 文件。');
      return;
    }
    if (file.size > 30 * 1024 * 1024) {
      setError('单个文件不能超过 30 MiB。');
      return;
    }
    setBusy(true); setError('');
    try {
      await knowledgeApi.uploadDocument(selectedID, file, consent);
      setFile(null); setConsent(false);
      await loadDocuments(selectedID);
    } catch (err) {
      setError(err instanceof Error ? err.message : '上传失败');
    } finally { setBusy(false); }
  };

  const search = async () => {
    if (!selectedID || !query.trim()) return;
    setBusy(true); setError('');
    try {
      const result = await knowledgeApi.search(selectedID, query.trim());
      setEvidence(result.evidence || []); setNoEvidence(result.noEvidence);
    } catch (err) {
      setError(err instanceof Error ? err.message : '检索失败');
    } finally { setBusy(false); }
  };

  const removeDocument = async (documentID: string) => {
    if (!selectedID || !window.confirm('删除后该文档不会再参与检索，确认继续？')) return;
    setBusy(true); setError('');
    try { await knowledgeApi.deleteDocument(selectedID, documentID); await loadDocuments(selectedID); }
    catch (err) { setError(err instanceof Error ? err.message : '删除失败'); }
    finally { setBusy(false); }
  };

  return (
    <main className="min-h-screen bg-slate-50 text-slate-800 p-5 md:p-10">
      <div className="mx-auto max-w-6xl">
        <header className="mb-8 flex flex-wrap items-center justify-between gap-4">
          <div>
            <p className="text-sm font-semibold text-indigo-600">DrawPilot · Personal RAG</p>
            <h1 className="mt-1 text-3xl font-bold tracking-tight">个人知识库</h1>
            <p className="mt-2 text-sm text-slate-500">上传资料，建立可追溯的私域检索证据，并在聊天中按需选择知识库。</p>
          </div>
          <button onClick={() => router.push('/')} className="rounded-lg border border-slate-200 bg-white px-4 py-2 text-sm font-medium hover:bg-slate-50">返回绘图台</button>
        </header>

        {error && <p role="alert" className="mb-4 rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-sm text-rose-700">{error}</p>}
        {ragUnavailable && <p className="mb-4 rounded-lg border border-amber-200 bg-amber-50 px-4 py-3 text-sm leading-6 text-amber-800">RAG 服务尚未启用。请在项目根目录 <code className="rounded bg-amber-100 px-1">.env</code> 中配置 MinIO、Qdrant、Embedding 与 Reranker 后设置 <code className="rounded bg-amber-100 px-1">RAG_ENABLED=true</code>，再重启后端。</p>}

        <section className="grid gap-6 lg:grid-cols-[280px_1fr]">
          <aside className="rounded-2xl border border-slate-200 bg-white p-4 shadow-sm">
            <h2 className="font-semibold">我的知识库</h2>
            <div className="mt-3 flex gap-2">
              <input value={newBaseName} onChange={(event) => setNewBaseName(event.target.value)} onKeyDown={(event) => event.key === 'Enter' && void createBase()} maxLength={128} placeholder="例如：审批制度" className="min-w-0 flex-1 rounded-lg border border-slate-200 px-3 py-2 text-sm outline-none focus:border-indigo-400" />
              <button disabled={ragUnavailable || busy || !newBaseName.trim()} onClick={() => void createBase()} className="rounded-lg bg-indigo-600 px-3 py-2 text-sm font-medium text-white disabled:opacity-50">新建</button>
            </div>
            <div className="mt-4 space-y-2">
              {bases.map((base) => <button key={base.id} onClick={() => setSelectedID(base.id)} className={`w-full rounded-lg px-3 py-2 text-left text-sm transition ${base.id === selectedID ? 'bg-indigo-50 text-indigo-700 ring-1 ring-indigo-200' : 'hover:bg-slate-50'}`}><span className="block truncate font-medium">{base.name}</span><span className="text-xs text-slate-400">{new Date(base.createdAt).toLocaleDateString()}</span></button>)}
              {bases.length === 0 && <p className="py-6 text-center text-sm text-slate-400">还没有知识库</p>}
            </div>
          </aside>

          <div className="space-y-6">
            <section className="rounded-2xl border border-slate-200 bg-white p-5 shadow-sm">
              <h2 className="font-semibold">{selectedBase ? `上传至「${selectedBase.name}」` : '请选择或创建知识库'}</h2>
              <p className="mt-2 rounded-lg bg-amber-50 p-3 text-sm leading-6 text-amber-800">隐私提示：文档原件保存于你的 MinIO；文档切片与检索查询将发送至第三方向量化与重排服务。请勿上传无权处理的资料。</p>
              <div className="mt-4 flex flex-wrap items-center gap-3">
                <input aria-label="选择文档" type="file" accept=".pdf,.docx,.md,.markdown,application/pdf,application/vnd.openxmlformats-officedocument.wordprocessingml.document,text/markdown" onChange={(event) => setFile(event.target.files?.[0] || null)} disabled={ragUnavailable || !selectedID || busy} className="text-sm" />
                {file && <span className="text-sm text-slate-500">{file.name} · {formatSize(file.size)}</span>}
              </div>
              <label className="mt-4 flex items-start gap-2 text-sm text-slate-600"><input type="checkbox" checked={consent} onChange={(event) => setConsent(event.target.checked)} disabled={ragUnavailable || !selectedID || busy} className="mt-1" /><span>我已了解并同意将文档切片发送至第三方向量化与重排服务。</span></label>
              <button onClick={() => void upload()} disabled={ragUnavailable || !selectedID || !file || !consent || busy} className="mt-4 rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white disabled:cursor-not-allowed disabled:opacity-50">{busy ? '处理中…' : '上传并建立索引'}</button>
            </section>

            <section className="rounded-2xl border border-slate-200 bg-white p-5 shadow-sm">
              <div className="flex items-center justify-between gap-4"><h2 className="font-semibold">文档状态</h2><span className="text-xs text-slate-400">pending / indexing 会每 3 秒刷新</span></div>
              <div className="mt-4 divide-y divide-slate-100">
                {documents.map((document) => <div key={document.id} className="flex items-center justify-between gap-4 py-3"><div className="min-w-0"><p className="truncate text-sm font-medium">文档版本 {document.version}</p><p className="mt-1 text-xs text-slate-500">{document.contentType} · {formatSize(document.sizeBytes)} {document.errorCode ? `· ${document.errorCode}` : ''}</p></div><div className="flex items-center gap-3"><span className={`rounded-full border px-2 py-1 text-xs font-medium ${statusStyle(document.status)}`}>{document.status}</span><button onClick={() => void removeDocument(document.documentId)} disabled={busy} className="text-xs font-medium text-rose-600 hover:text-rose-800">删除</button></div></div>)}
                {selectedID && documents.length === 0 && <p className="py-8 text-center text-sm text-slate-400">尚未上传文档</p>}
              </div>
            </section>

            <section className="rounded-2xl border border-slate-200 bg-white p-5 shadow-sm">
              <h2 className="font-semibold">检索预览</h2>
              <div className="mt-3 flex gap-2"><input value={query} onChange={(event) => setQuery(event.target.value)} onKeyDown={(event) => event.key === 'Enter' && void search()} placeholder="例如：审批流程由谁负责？" disabled={ragUnavailable || !selectedID || busy} className="min-w-0 flex-1 rounded-lg border border-slate-200 px-3 py-2 text-sm outline-none focus:border-indigo-400" /><button onClick={() => void search()} disabled={ragUnavailable || !selectedID || !query.trim() || busy} className="rounded-lg border border-indigo-200 bg-indigo-50 px-4 py-2 text-sm font-medium text-indigo-700 disabled:opacity-50">检索</button></div>
              {noEvidence && <p className="mt-4 text-sm text-amber-700">个人知识库未找到依据。</p>}
              <div className="mt-4 space-y-3">{evidence.map((item) => <article key={`${item.citation}-${item.score}`} className="rounded-lg border border-slate-100 bg-slate-50 p-3"><p className="text-xs font-semibold text-indigo-600">{item.citation}</p><p className="mt-1 whitespace-pre-wrap text-sm leading-6 text-slate-700">{item.content}</p></article>)}</div>
            </section>
          </div>
        </section>
      </div>
    </main>
  );
}
