import { createContext, useContext } from 'react';

/** Presentation may pause while the authoritative Store continues receiving Runtime events. */
export const ChatForegroundContext = createContext(true);
export const useChatForeground = () => useContext(ChatForegroundContext);
