package main

import (
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	_ "modernc.org/sqlite"
)

var db *sql.DB

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		return origin == "" || strings.Contains(origin, r.Host)
	},
}

var (
	mu      sync.Mutex
	clients = make(map[string]*Client) // name -> client
)

func addUserConn(c *Client) {
	mu.Lock()
	old := clients[c.Name] // looking for old session
	clients[c.Name] = c    // adding new session
	mu.Unlock()

	if old != nil && old != c {
		msg := websocket.FormatCloseMessage(4000, "kicked")                             // 4000 - accouns is online from another device
		old.Conn.WriteControl(websocket.CloseMessage, msg, time.Now().Add(time.Second)) // give a second to packet to be deilvered to old session
		old.Conn.Close()
		log.Println("kicked old session for:", c.Name)
	}
}

func handler(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Println("upgrade error", err)
		return
	}

	conn.SetReadLimit(64 * 1024) // one JSON is 64 KByte maximum

	cl := &Client{Conn: conn} // adding new client without name yet
	// struct Client could be found in structures.go

	defer func() { // if disconnected
		conn.Close()
		mu.Lock()
		if cl.Name != "" && clients[cl.Name] == cl {
			delete(clients, cl.Name)
		}
		mu.Unlock()
	}()

	cl.Conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	cl.Conn.SetPongHandler(func(string) error {
		cl.Conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	go heartBeat(cl)

	log.Println("new connection", cl.Conn.RemoteAddr())

	for {
		_, data, err := cl.Conn.ReadMessage()

		if err != nil {
			log.Println("error reading message:", err)
			return
		}

		var req Packet // could be found in structures.go

		err = json.Unmarshal(data, &req)

		if err != nil {
			log.Println("error json unmarshal:", err)
			continue
		}

		switch req.Type {
		case "reg":
			regWS(cl, &req)
		case "login":
			loginWS(cl, &req)
		case "auth":
			authWS(cl, &req)
		case "sendMsg":
			sendMsgWS(cl, &req)
		case "editMsg":
			editMsgWS(cl, &req)
		case "forwardMsg":
			forwardMsgWS(cl, &req)
		case "delMsg":
			delMsgWS(cl, &req)
		case "chatRead":
			chatReadWS(cl, &req)
		case "getHistory":
			getHistoryWS(cl, &req)
		case "getChats":
			getChatsWS(cl)
		case "createChat":
			createChatWS(cl, &req)
		case "delChat":
			delChatWS(cl, &req)
		case "getGroupMembers":
			getGroupMembersWS(cl, &req)
		case "getCustomNames":
			getCustomNamesWS(cl)
		case "makeCustomName":
			makeCustomNameWS(cl, &req)
		case "delCustomName":
			delCustomNameWS(cl, &req)
		case "savePushSub":
			savePushSubWS(cl, &req)
		case "createContact":
			createContactWS(cl, &req)
		case "delContact":
			delContactWS(cl, &req)
		case "getContacts":
			getContactsWS(cl)
		case "addUser":
			addUserWS(cl, &req)
		case "delUser":
			delUserWS(cl, &req)
		case "renameGroup":
			renameGroupWS(cl, &req)
		case "isAdmin":
			isAdminWS(cl, &req)
		default:
			log.Println("unknown type:", req.Type)
		}
	}
}
