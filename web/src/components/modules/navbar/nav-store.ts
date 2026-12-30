import { create } from 'zustand'
import { persist } from 'zustand/middleware'

const NAV_ORDER = ['home', 'usage', 'site', 'channel', 'group', 'log', 'setting'] as const
export type NavItem = (typeof NAV_ORDER)[number]

interface NavState {
    activeItem: NavItem
    prevItem: NavItem | null
    direction: number
    setActiveItem: (item: NavItem) => void
}

export const useNavStore = create<NavState>()(
    persist(
        (set, get) => ({
            activeItem: 'home',
            prevItem: null,
            direction: 0,
            setActiveItem: (item) => {
                const { activeItem } = get()
                const currentIndex = NAV_ORDER.indexOf(activeItem)
                const newIndex = NAV_ORDER.indexOf(item)
                const direction = newIndex > currentIndex ? 1 : -1

                set({
                    activeItem: item,
                    prevItem: activeItem,
                    direction
                })
            },
        }),
        {
            name: 'nav-storage',
            // Older tabs can reopen on the former pricing page.
            merge: (saved, current) => {
                const state = saved as { activeItem?: string; prevItem?: string } | undefined;
                const item = state?.activeItem === 'model' ? 'setting' : state?.activeItem;
                return {
                    ...current,
                    activeItem: NAV_ORDER.find(key => key === item) ?? current.activeItem,
                    prevItem: NAV_ORDER.find(key => key === state?.prevItem) ?? null,
                };
            },
        }
    )
)
