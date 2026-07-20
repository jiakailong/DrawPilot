'use client';

import { useState } from 'react';
import { useRouter } from 'next/navigation';
import { authApi } from '@/api/auth';

export default function Login() {
  const router = useRouter();
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [isRegistering, setIsRegistering] = useState(false);
  const [msg, setMsg] = useState({ text: '', type: '' });

  const handleLogin = async (event: React.FormEvent) => {
    event.preventDefault();
    setMsg({ text: '', type: '' });

    if (!username || !password) {
      setMsg({ text: '请输入账号与密码。', type: 'error' });
      return;
    }

    try {
      const user = isRegistering
        ? await authApi.register(username, password)
        : await authApi.login(username, password);
      setMsg({ text: `已登录为 ${user.username}，正在跳转…`, type: 'info' });
      router.replace('/');
    } catch (error) {
      setMsg({ text: error instanceof Error ? error.message : '认证失败，请稍后重试。', type: 'error' });
    }
  };

  const toggleMode = () => {
    setIsRegistering(value => !value);
    setMsg({ text: '', type: '' });
  };

  return (
    <main className="theme-bg-gradient min-h-screen flex items-center justify-center p-5 sm:p-8">
      <section className="theme-card w-full max-w-[420px] rounded-[20px] p-6 sm:p-8 shadow-[0_24px_80px_rgba(0,0,0,0.38)]">
        <div className="mb-7 flex items-center gap-3">
          <div className="w-10 h-10 rounded-[13px] grid place-items-center bg-gradient-to-br from-[#62f6c7] to-[#5aa9ff] text-[rgba(7,10,18,0.94)] font-extrabold text-base">AI</div>
          <div>
            <p className="m-0 text-sm font-semibold text-[rgba(255,255,255,0.92)]">DrawPilot</p>
            <p className="m-0 mt-0.5 text-xs text-[rgba(255,255,255,0.48)]">智能绘图工作台</p>
          </div>
        </div>

        <h1 className="m-0 text-[24px] leading-tight text-[rgba(255,255,255,0.94)] font-bold">{isRegistering ? '创建账号' : '欢迎登录'}</h1>
        <p className="m-0 mt-2 mb-6 text-sm leading-6 text-[rgba(255,255,255,0.56)]">
          {isRegistering ? '填写账号和密码，注册后将自动登录。' : '请输入你的账号和密码以继续。'}
        </p>

        <form onSubmit={handleLogin} autoComplete="on" className="space-y-4">
          <div className="flex flex-col gap-2">
            <label htmlFor="username" className="text-sm text-[rgba(255,255,255,0.72)]">账号</label>
            <input
              id="username"
              type="text"
              value={username}
              onChange={(event) => setUsername(event.target.value)}
              placeholder="请输入账号"
              autoComplete="username"
              className="w-full rounded-[12px] theme-input p-3 outline-none transition-all duration-180 text-sm"
            />
          </div>

          <div className="flex flex-col gap-2">
            <label htmlFor="password" className="text-sm text-[rgba(255,255,255,0.72)]">密码</label>
            <input
              id="password"
              type="password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              placeholder="请输入密码"
              autoComplete={isRegistering ? 'new-password' : 'current-password'}
              className="w-full rounded-[12px] theme-input p-3 outline-none transition-all duration-180 text-sm"
            />
          </div>

          <button type="submit" className="theme-btn w-full rounded-[12px] p-3 font-bold cursor-pointer border-0 transition-transform active:translate-y-[1px] active:brightness-[0.98] text-sm">
            {isRegistering ? '注册并登录' : '登录'}
          </button>
        </form>

        <button type="button" onClick={toggleMode} className="mt-4 w-full bg-transparent border-0 p-1 text-center text-sm font-medium text-[#70dbef] cursor-pointer hover:text-[#9beaff]">
          {isRegistering ? '已有账号？去登录' : '还没有账号？创建账号'}
        </button>

        <div role="status" className={`min-h-[22px] mt-4 text-sm leading-5 ${msg.type === 'error' ? 'text-[#ff5a7a]' : 'text-[rgba(255,255,255,0.56)]'}`}>
          {msg.text}
        </div>
      </section>
    </main>
  );
}
