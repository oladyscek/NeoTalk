package main

import (
	"encoding/json"
	"log"
	"time"

	"github.com/gorilla/websocket"
	_ "modernc.org/sqlite"
)

func (c *Client) send(p Packet) {
	data, err := json.Marshal(p)
	if err != nil {
		log.Println("marshal:", err)
		return
	}
	c.WriteMu.Lock()
	defer c.WriteMu.Unlock()
	if err := c.Conn.WriteMessage(websocket.TextMessage, data); err != nil {
		log.Println("write:", err)
	}
}

func regWS(c *Client, req *Packet) {
	log.Println("REG REQUEST:", req.Name)

	ok := reg(req.Name, req.Password) // reg could be found in dbFunctions.go
	if !ok {
		c.send(Packet{Type: "regStatus", Answer: "failed"})
		return
	}

	token, err := addToken(req.Name) // adding a new token, func also in dbFunctions.go
	if err != nil {
		log.Println("addToken after reg:", err)
		c.send(Packet{Type: "regStatus", Answer: "failed"})
		return
	}

	c.Name = req.Name
	addUserConn(c) // adding Client struct in map after sucsessful reg

	c.send(Packet{Type: "regStatus", Answer: "ok", Token: token})
}

func loginWS(c *Client, req *Packet) {
	log.Println("LOGIN REQUEST:", req.Name)

	ok := login(req.Name, req.Password)
	if !ok {
		c.send(Packet{Type: "loginStatus", Answer: "denied"})
		return
	}

	token, err := addToken(req.Name)
	if err != nil {
		log.Println("addToken:", err)
		c.send(Packet{Type: "loginStatus", Answer: "failed"})
		return
	}

	c.Name = req.Name
	addUserConn(c)

	c.send(Packet{Type: "loginStatus", Answer: "ok", Token: token})
}

func sendMsgWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "msgStatus", Answer: "not logged in"})
		return
	}

	if len(req.Text) == 0 || len(req.Text) > 2000 { // not 0 symbols and not more than 2000
		c.send(Packet{Type: "msgStatus", Answer: "invalidMsgLength"})
		return
	}

	now := time.Now() // not more than 5 messages/second
	if now.Sub(c.LastMsgTime) > time.Second {
		c.MsgCount = 0
		c.LastMsgTime = now
	}
	c.MsgCount++
	if c.MsgCount > 5 {
		c.send(Packet{Type: "msgStatus", Answer: "slow_down"})
		return
	}

	chatID, id, group, isGroup, ok := sendMsg(req, c.Name)

	if !ok {
		c.send(Packet{Type: "msgStatus", Answer: "failed"})
		return
	}

	if !isGroup {

		if len(group) <= 0 {
			c.send(Packet{Type: "msgStatus", Answer: "failed"})
			return
		}

		mu.Lock() // finding a recipient
		recipient, _ := clients[group[0]]
		mu.Unlock()

		if recipient != nil {
			recipient.send(Packet{
				Type:   "incomedMsg",
				From:   c.Name,
				To:     group[0],
				MsgId:  int(id),
				ChatID: int(chatID),
				Text:   req.Text})
		} else {
			go sendPushNotification(group[0], "NeoTalk: "+c.Name, req.Text)
		}
	} else {
		members := make([]*Client, 0, len(group))
		offlineNames := make([]string, 0, len(group))

		mu.Lock()
		for _, name := range group {
			if cl, ok := clients[name]; ok {
				members = append(members, cl)
			} else {
				offlineNames = append(offlineNames, name)
			}
		}
		mu.Unlock()

		for _, m := range members { // broadcast for all members
			m.send(Packet{
				Type:   "incomedMsg",
				From:   c.Name,
				MsgId:  int(id),
				ChatID: int(chatID),
				Text:   req.Text,
			})
		}
		for _, name := range offlineNames {
			go sendPushNotification(name, "NeoTalk: "+c.Name, req.Text)
		}
	}
	c.send(Packet{Type: "msgStatus", Answer: "ok", MsgId: int(id), ChatID: int(chatID)})
}

func createChatWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "newChatStatus", Answer: "not logged in"})
		return
	}

	mu.Lock() // finding a recepient
	r, exist := clients[req.To]
	mu.Unlock()

	ok, id := createChat(req, c.Name) // adding to db, could be found in dbFunctions

	if ok {
		c.send(Packet{Type: "newChatStatus", Answer: "ok", ChatID: id})

		if !req.IsGroup {
			if exist { // sending to recepient alert about new chat
				r.send(Packet{Type: "newChat", ChatID: id})
			}
		} else {
			var users []string // group members except creator
			err := json.Unmarshal(req.Data, &users)

			if err != nil {
				c.send(Packet{Type: "newChatStatus", Answer: "failed"})
				return
			}

			members := make([]*Client, 0, len(users))

			mu.Lock() // getting all online users from group
			for _, user := range users {
				r, exist := clients[user]
				if exist {
					members = append(members, r)
				}
			}
			mu.Unlock()

			for _, r := range members { // sending to all members alert about new chat
				r.send(Packet{Type: "newChat", ChatID: id})
			}
		}

	} else {
		c.send(Packet{Type: "newChatStatus", Answer: "failed"})
	}
}

func getChatsWS(c *Client) {
	if c.Name == "" {
		c.send(Packet{Type: "getChatStatus", Answer: "not logged in"})
		return
	}

	list, ok := getChats(c.Name) // could be found in dbFunctions.go

	if !ok {
		c.send(Packet{Type: "getChatStatus", Answer: "failed"})
		return
	}

	data, err := json.Marshal(list)

	if err != nil {
		log.Println(err)
		c.send(Packet{Type: "getChatStatus", Answer: "failed"})
		return
	}

	c.send(Packet{Type: "getChatStatus", Answer: "ok", Data: data})
}

func getHistoryWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "getHistoryStatus", Answer: "not logged in"})
		return
	}

	list, ok := getHistory(req, c.Name)

	if !ok {
		c.send(Packet{Type: "getHistoryStatus", Answer: "failed"})
		return
	}

	hasMore := len(list) == 101

	if hasMore {
		list = list[:100]
	}

	data, err := json.Marshal(list)

	if err != nil {
		log.Println(err)
		c.send(Packet{Type: "getHistoryStatus", Answer: "failed"})
		return
	}

	c.send(Packet{Type: "getHistoryStatus", Answer: "ok", Data: data, HasMore: hasMore})
}

func authWS(c *Client, req *Packet) {
	name, ok := authCheck(req.Token) // could be found in dbFunctions.go
	if !ok {
		c.send(Packet{Type: "authStatus", Answer: "denied"})
		return
	}

	ok = updateToken(req.Token) // could be found in dbFunctions.go

	if !ok {
		log.Println("updateToken error")
		c.send(Packet{Type: "authStatus", Answer: "failed"})
		return
	}

	c.Name = name
	addUserConn(c)

	c.send(Packet{Type: "authStatus", Answer: "ok", Name: name})
}

func delMsgWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "delMsgStatus", Answer: "not logged in"})
		return
	}

	group, isGroup, ok := delMsg(c.Name, req) // could be found in dbFunctions.go

	if !ok {
		c.send(Packet{Type: "delMsgStatus", Answer: "failed"})
		return
	}

	c.send(Packet{Type: "delMsgStatus", Answer: "ok"})

	if !isGroup {
		mu.Lock()
		r, exist := clients[group[0]] // for DM
		mu.Unlock()

		if exist {
			r.send(Packet{Type: "delMsg", MsgId: req.MsgId})
		}

	} else {
		members := make([]*Client, 0, len(group))

		mu.Lock()
		for _, u := range group {
			user, exist := clients[u]
			if exist {
				members = append(members, user)
			}
		}
		mu.Unlock()

		for _, cl := range members {
			cl.send(Packet{Type: "delMsg", MsgId: req.MsgId})
		}

	}

}

func chatReadWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "chatReadStatus", Answer: "not logged in"})
		return
	}

	group, ok := chatRead(c.Name, req)

	if ok {
		c.send(Packet{Type: "chatReadStatus", Answer: "ok"})

		members := make([]*Client, 0, len(group))

		mu.Lock()
		for _, u := range group {
			user, exist := clients[u]
			if exist {
				members = append(members, user)
			}
		}
		mu.Unlock()

		for _, cl := range members {
			cl.send(Packet{Type: "chatRead", ChatID: req.ChatID})
		}
	} else {
		c.send(Packet{Type: "chatReadStatus", Answer: "failed"})
	}
}

func savePushSubWS(c *Client, req *Packet) {
	if c.Name == "" {
		return
	}
	if savePushSub(c.Name, string(req.Data)) {
		log.Println("push subscription saved for:", c.Name)
	}
}

func delChatWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "delChatStatus", Answer: "not logged in"})
		return
	}

	group, isGroup, ok := delChat(c.Name, req)

	if !ok {
		c.send(Packet{Type: "delChatStatus", Answer: "failed"})
		return
	}

	c.send(Packet{Type: "delChatStatus", Answer: "ok", ChatID: req.ChatID})

	if !isGroup {
		mu.Lock()
		r, exist := clients[group[0]]
		mu.Unlock()

		if exist {
			r.send(Packet{Type: "delChat", ChatID: req.ChatID})
		}
	} else {
		msgText := c.Name + " left the group"

		msgID, dbOk := addSystemMessage(req.ChatID, msgText)

		members := make([]*Client, 0, len(group))
		mu.Lock()
		for _, u := range group {
			user, exist := clients[u]
			if exist {
				members = append(members, user)
			}
		}
		mu.Unlock()

		if dbOk {
			for _, cl := range members {
				cl.send(Packet{
					Type:   "incomedMsg",
					From:   "SYSTEM",
					ChatID: req.ChatID,
					MsgId:  int(msgID),
					Text:   msgText,
				})
			}
		}
	}
}

func getGroupMembersWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "getGroupMembersStatus", Answer: "not logged in"})
		return
	}

	members, ok := getGroupMembers(c.Name, req)

	if !ok {
		c.send(Packet{Type: "getGroupMembersStatus", Answer: "failed"})
		return
	}

	data, err := json.Marshal(members)

	if err != nil {
		log.Println(err)
		c.send(Packet{Type: "getGroupMembersStatus", Answer: "failed"})
		return
	}

	c.send(Packet{Type: "getGroupMembersStatus", Answer: "ok", Data: data})
}

func makeCustomNameWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "makeCustomNameStatus", Answer: "not logged in"})
		return
	}

	ok := makeCustomName(c.Name, req)

	if !ok {
		c.send(Packet{Type: "makeCustomNameStatus", Answer: "failed"})
		return
	}

	c.send(Packet{Type: "makeCustomNameStatus", Answer: "ok"})
}

func delCustomNameWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "delCustomNameStatus", Answer: "not logged in"})
		return
	}

	ok := delCustomName(c.Name, req)

	if !ok {
		c.send(Packet{Type: "delCustomNameStatus", Answer: "failed"})
		return
	}

	c.send(Packet{Type: "delCustomNameStatus", Answer: "ok"})
}

func editMsgWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "editMsgStatus", Answer: "not logged in"})
		return
	}

	if len(req.Text) == 0 || len(req.Text) > 2000 { // not 0 symbols and not more than 2000
		c.send(Packet{Type: "msgStatus", Answer: "invalidMsgLength"})
		return
	}

	group, isGroup, ok := editMsg(c.Name, req)

	if !ok {
		c.send(Packet{Type: "editMsgStatus", Answer: "failed"})
		return
	}

	c.send(Packet{Type: "editMsgStatus", Answer: "ok"})

	if !isGroup {
		mu.Lock()
		r, exist := clients[group[0]] // for DM
		mu.Unlock()

		if exist {
			r.send(Packet{Type: "editMsg", MsgId: req.MsgId, Text: req.Text})
		}
	} else {
		members := make([]*Client, 0, len(group))

		mu.Lock()
		for _, u := range group {
			user, exist := clients[u]
			if exist {
				members = append(members, user)
			}
		}
		mu.Unlock()

		for _, cl := range members {
			cl.send(Packet{Type: "editMsg", MsgId: req.MsgId, Text: req.Text})
		}
	}
}

func getCustomNamesWS(c *Client) {
	if c.Name == "" {
		c.send(Packet{Type: "getCustomNamesStatus", Answer: "not logged in"})
		return
	}

	list, ok := getCustomNames(c.Name)

	if !ok {
		c.send(Packet{Type: "getCustomNamesStatus", Answer: "failed"})
		return
	}

	data, err := json.Marshal(list)

	if err != nil {
		log.Println(err)
		c.send(Packet{Type: "getCustomNamesStatus", Answer: "failed"})
		return
	}

	c.send(Packet{Type: "getCustomNamesStatus", Answer: "ok", Data: data})
}

func forwardMsgWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "forwardMsgStatus", Answer: "not logged in"})
		return
	}

	group, msg, isGroup, ok := forwardMsg(c.Name, req)

	if !ok {
		c.send(Packet{Type: "forwardMsgStatus", Answer: "failed"})
		return
	}

	c.send(Packet{Type: "forwardMsgStatus", Answer: "ok", MsgId: msg.Id, ChatID: req.ChatID})

	if !isGroup {
		mu.Lock()
		r, exist := clients[group[0]]
		mu.Unlock()

		if exist {
			r.send(Packet{
				Type:          "incomedMsg",
				From:          c.Name,
				ChatID:        req.ChatID,
				MsgId:         msg.Id,
				Text:          msg.Message,
				ForwardedFrom: msg.ForwardedFrom,
			})
		} else {
			go sendPushNotification(group[0], "NeoTalk: "+c.Name, msg.Message)
		}

	} else {
		members := make([]*Client, 0, len(group))
		offlineNames := make([]string, 0, len(group))

		mu.Lock()
		for _, u := range group {
			user, exist := clients[u]
			if exist {
				members = append(members, user)
			} else {
				offlineNames = append(offlineNames, u)
			}
		}
		mu.Unlock()

		for _, r := range members {
			r.send(Packet{
				Type:          "incomedMsg",
				From:          c.Name,
				ChatID:        req.ChatID,
				MsgId:         msg.Id,
				Text:          msg.Message,
				ForwardedFrom: msg.ForwardedFrom,
			})
		}

		for _, name := range offlineNames {
			go sendPushNotification(name, "NeoTalk: "+c.Name, msg.Message)
		}
	}
}

func createContactWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "makeContactStatus", Answer: "not logged in"})
		return
	}

	ok := makeContact(c.Name, req)

	if !ok {
		c.send(Packet{Type: "makeContactStatus", Answer: "failed"})
		return
	}

	c.send(Packet{Type: "makeContactStatus", Answer: "ok"})
}

func delContactWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "delContactStatus", Answer: "not logged in"})
		return
	}

	ok := delContact(c.Name, req)

	if !ok {
		c.send(Packet{Type: "delContactStatus", Answer: "failed"})
		return
	}

	c.send(Packet{Type: "delContactStatus", Answer: "ok"})
}

func getContactsWS(c *Client) {
	if c.Name == "" {
		c.send(Packet{Type: "getContactsStatus", Answer: "not logged in"})
		return
	}

	list, ok := getContacts(c.Name)

	if !ok {
		c.send(Packet{Type: "getContactsStatus", Answer: "failed"})
		return
	}

	data, err := json.Marshal(list)

	if err != nil {
		log.Println(err)
		c.send(Packet{Type: "getContactsStatus", Answer: "failed"})
		return
	}

	c.send(Packet{Type: "getContactsStatus", Answer: "ok", Data: data})
}

func addUserWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "addUserStatus", Answer: "not logged in"})
		return
	}

	group, ok := addUser(c.Name, req)

	if !ok {
		c.send(Packet{Type: "addUserStatus", Answer: "failed"})
		return
	}

	msgText := c.Name + " added " + req.Name

	msgID, dbOk := addSystemMessage(req.ChatID, msgText)

	members := make([]*Client, 0, len(group))

	mu.Lock()
	for _, u := range group {
		user, exist := clients[u]
		if exist {
			members = append(members, user)
		}
	}
	mu.Unlock()

	mu.Lock()
	r, exist := clients[req.Name]
	mu.Unlock()

	if exist {
		r.send(Packet{Type: "newChat", ChatID: req.ChatID})
	}

	if dbOk {
		for _, cl := range members {
			cl.send(Packet{
				Type:   "incomedMsg",
				From:   "SYSTEM",
				ChatID: req.ChatID,
				MsgId:  int(msgID),
				Text:   msgText,
			})
		}
	}
	c.send(Packet{Type: "addUserStatus", ChatID: req.ChatID, Answer: "ok"})
}

func delUserWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "delUserStatus", Answer: "not logged in"})
		return
	}

	group, ok := delUser(c.Name, req)

	if !ok {
		c.send(Packet{Type: "delUserStatus", Answer: "failed"})
		return
	}

	msgText := c.Name + " deleted " + req.Name

	msgID, dbOk := addSystemMessage(req.ChatID, msgText)

	members := make([]*Client, 0, len(group))

	mu.Lock()
	for _, u := range group {
		user, exist := clients[u]
		if exist {
			members = append(members, user)
		}
	}
	mu.Unlock()

	mu.Lock()
	r, exist := clients[req.Name]
	mu.Unlock()

	if exist {
		r.send(Packet{Type: "removedChat", ChatID: req.ChatID})
	}

	if dbOk {
		for _, cl := range members {
			cl.send(Packet{
				Type:   "incomedMsg",
				From:   "SYSTEM",
				ChatID: req.ChatID,
				MsgId:  int(msgID),
				Text:   msgText,
			})
		}
	}
	c.send(Packet{Type: "delUserStatus", ChatID: req.ChatID, Answer: "ok"})
}

func renameGroupWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "renameGroupStatus", Answer: "not logged in"})
		return
	}

	group, ok := renameGroup(c.Name, req)

	if !ok {
		c.send(Packet{Type: "renameGroupStatus", Answer: "failed"})
		return
	}

	msgText := c.Name + " set group name to " + req.Name

	msgID, dbOk := addSystemMessage(req.ChatID, msgText)

	members := make([]*Client, 0, len(group))

	mu.Lock()
	for _, u := range group {
		user, exist := clients[u]
		if exist {
			members = append(members, user)
		}
	}
	mu.Unlock()

	if dbOk {
		for _, cl := range members {
			cl.send(Packet{Type: "renamedGroup", ChatID: req.ChatID, Name: req.Name})
			cl.send(Packet{
				Type:   "incomedMsg",
				From:   "SYSTEM",
				ChatID: req.ChatID,
				MsgId:  int(msgID),
				Text:   msgText,
			})
		}
	}
	c.send(Packet{Type: "renameGroupStatus", ChatID: req.ChatID, Answer: "ok"})
}

func isAdminWS(c *Client, req *Packet) {
	if c.Name == "" {
		c.send(Packet{Type: "isAdminStatus", Answer: "not logged in"})
		return
	}

	ok, admin := isAdmin(c.Name, req)

	if !ok {
		c.send(Packet{Type: "isAdminStatus", Answer: "failed"})
		return
	}

	c.send(Packet{Type: "isAdminStatus", Answer: "ok", IsAdmin: admin})
}
