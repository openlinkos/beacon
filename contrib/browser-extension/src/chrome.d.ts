// The few WebExtension APIs the extension uses, typed by hand (no @types/chrome): the promise-returning
// forms of Manifest V3, which Chrome, Edge and Firefox all offer under chrome.*.

declare namespace chrome {
  namespace runtime {
    interface MessageSender {
      id?: string
      url?: string
      origin?: string
      frameId?: number
      tab?: tabs.Tab
    }
    interface Manifest {
      version: string
    }
    const id: string
    const lastError: { message?: string } | undefined
    function getURL(path: string): string
    function getManifest(): Manifest
    function openOptionsPage(): Promise<void>
    function sendMessage<T = unknown>(message: unknown): Promise<T>
    const onMessage: {
      addListener(cb: (message: any, sender: MessageSender, sendResponse: (response?: unknown) => void) => boolean | void): void
    }
    const onStartup: { addListener(cb: () => void): void }
    const onInstalled: { addListener(cb: () => void): void }
    const getContexts: ((filter: { contextTypes?: string[]; documentUrls?: string[] }) => Promise<unknown[]>) | undefined
  }

  namespace storage {
    interface StorageArea {
      get(keys?: string | string[] | null): Promise<Record<string, any>>
      set(items: Record<string, unknown>): Promise<void>
      remove(keys: string | string[]): Promise<void>
    }
    const local: StorageArea
    const session: StorageArea
    const onChanged: { addListener(cb: (changes: Record<string, { oldValue?: unknown; newValue?: unknown }>, area: string) => void): void }
  }

  namespace tabs {
    interface Tab {
      id?: number
      windowId?: number
      url?: string
      active?: boolean
      title?: string
    }
    interface ChangeInfo {
      url?: string
      status?: string
    }
    function create(props: { url: string; active?: boolean }): Promise<Tab>
    function get(id: number): Promise<Tab>
    function query(q: { active?: boolean; currentWindow?: boolean; lastFocusedWindow?: boolean }): Promise<Tab[]>
    function remove(id: number): Promise<void>
    function update(id: number, props: { active?: boolean }): Promise<Tab>
    function sendMessage<T = unknown>(tabId: number, message: unknown, options?: { frameId?: number }): Promise<T>
    function captureVisibleTab(windowId?: number, options?: { format?: 'png' | 'jpeg'; quality?: number }): Promise<string>
    const onUpdated: { addListener(cb: (tabId: number, changeInfo: ChangeInfo, tab: Tab) => void): void }
    const onRemoved: { addListener(cb: (tabId: number) => void): void }
  }

  namespace windows {
    function create(props: { url: string; type?: 'popup' | 'normal'; width?: number; height?: number; focused?: boolean }): Promise<{ id?: number }>
    function update(id: number, props: { focused?: boolean }): Promise<unknown>
    function remove(id: number): Promise<void>
    const onRemoved: { addListener(cb: (windowId: number) => void): void }
  }

  namespace permissions {
    interface Permissions {
      origins?: string[]
      permissions?: string[]
    }
    function request(p: Permissions): Promise<boolean>
    function contains(p: Permissions): Promise<boolean>
    function remove(p: Permissions): Promise<boolean>
  }

  namespace scripting {
    interface InjectionResult<T> {
      frameId: number
      result?: T
    }
    function executeScript<A extends unknown[], R>(injection: {
      target: { tabId: number; frameIds?: number[]; allFrames?: boolean }
      func: (...args: A) => R
      args?: A
      world?: 'ISOLATED' | 'MAIN'
    }): Promise<InjectionResult<Awaited<R>>[]>
    interface RegisteredContentScript {
      id: string
      matches?: string[]
      js?: string[]
      runAt?: 'document_start' | 'document_end' | 'document_idle'
      allFrames?: boolean
      persistAcrossSessions?: boolean
      world?: 'ISOLATED' | 'MAIN'
    }
    function registerContentScripts(scripts: RegisteredContentScript[]): Promise<void>
    function unregisterContentScripts(filter?: { ids?: string[] }): Promise<void>
    function getRegisteredContentScripts(filter?: { ids?: string[] }): Promise<RegisteredContentScript[]>
  }

  namespace alarms {
    interface Alarm {
      name: string
    }
    function create(name: string, info: { when?: number; delayInMinutes?: number }): Promise<void> | void
    function clear(name: string): Promise<boolean>
    const onAlarm: { addListener(cb: (alarm: Alarm) => void): void }
  }

  // Chrome and Edge only; undefined in Firefox.
  namespace offscreen {
    function createDocument(params: { url: string; reasons: string[]; justification: string }): Promise<void>
    function closeDocument(): Promise<void>
  }

  namespace commands {
    interface Command {
      name?: string
      shortcut?: string
      description?: string
    }
    function getAll(): Promise<Command[]>
    const onCommand: { addListener(cb: (command: string, tab?: tabs.Tab) => void): void }
  }

  namespace i18n {
    function getMessage(name: string, substitutions?: string | string[]): string
    function getUILanguage(): string
  }
}
