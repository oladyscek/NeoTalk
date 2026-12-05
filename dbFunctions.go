package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"log"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

var validUsername = regexp.MustCompile(`^[a-zA-Z0-9_а-яА-ЯёЁ]{3,20}$`)

var reservedNames = map[string]bool{
	"neotalkadmin": true, "neotalk_admin": true,
	"neotalkmod": true, "neotalksupport": true, "neotalkbot": true,
	"admin": true, "administrator": true, "root": true, "moderator": true,
	"mod": true, "owner": true, "staff": true, "sysop": true,
	"support": true, "help": true, "security": true, "system": true,
	"server": true, "bot": true, "info": true, "news": true,
	"noreply": true, "no-reply": true,
	"www": true, "mail": true, "api": true, "webmaster": true,
	"localhost": true, "null": true, "undefined": true,
	"test": true, "demo": true, "guest": true, "user": true,
}

func isReserved(name string) bool {
	return reservedNames[strings.ToLower(name)]
}

func reg(name string, password string) bool {
	if name == "" || password == "" {
		return false
	}

	name = strings.TrimSpace(name)

	if isReserved(name) {
		return false
	}

	if !validUsername.MatchString(name) || password == "" {
		return false
	}

	var isExist int

	err := db.QueryRow(`--sql
	SELECT EXISTS(SELECT 1 from users where name = ? COLLATE NOCASE)`, name).Scan(&isExist)

	if err != nil {
		log.Println(err)
		return false
	}

	if isExist == 1 {
		return false
	}

	hash, _ := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	_, err = db.Exec(`--sql
		insert into users (name, password) values (?,?)`, name, string(hash))
	if err != nil {
		log.Println("ERROR CANNOT REG:", err)
		return false
	}
	return true

}

func login(name string, password string) bool {

	name = strings.TrimSpace(name)

	if !validUsername.MatchString(name) || password == "" {
		return false
	}

	var hash string

	err := db.QueryRow(`--sql
	SELECT password FROM users WHERE name = ? COLLATE NOCASE`, name).Scan(&hash)

	if err != nil {
		log.Println(err)
	}

	err = bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	if err == nil {
		return true
	}
	return false
}

func createChat(req *Packet, creator string) (bool, int) {
	if !req.IsGroup {

		var isExist int

		if strings.EqualFold(req.To, "SYSTEM") {
			return false, -1
		}

		err := db.QueryRow(`--sql
			SELECT EXISTS(SELECT 1 from users where name = ? COLLATE NOCASE)`, req.To).Scan(&isExist) //checking existance of second user

		if err != nil {
			log.Println(err)
			return false, -1
		}

		if isExist == 0 { // if second user do not exist
			return false, -1
		}

		var userId int

		err = db.QueryRow(`--sql
				SELECT id from users where name = ? COLLATE NOCASE`, req.To).Scan(&userId) // searching id of second user

		if err != nil {
			log.Println(err)
			return false, -1
		}

		var creatorId int

		err = db.QueryRow(`--sql
				SELECT id from users where name = ? COLLATE NOCASE`, creator).Scan(&creatorId) // searching id of creator

		if err != nil {
			log.Println(err)
			return false, -1
		}

		var existingChatID int

		err = db.QueryRow(`--sql
				SELECT c.id FROM chats c
				JOIN chat_members cm1 ON cm1.chat_id = c.id AND cm1.user_id = ?
				JOIN chat_members cm2 ON cm2.chat_id = c.id AND cm2.user_id = ?
				WHERE c.is_group = 0
				LIMIT 1`, creatorId, userId).Scan(&existingChatID) // checking existance of chat between 2 users

		if err == nil {
			return true, existingChatID // if exist just show to user existing chat
		}

		if err != sql.ErrNoRows { // if real error
			log.Println("check chat error:", err)
			return false, -1
		}

		res, err := db.Exec(`--sql
				INSERT INTO chats DEFAULT VALUES`) // creating new chat

		if err != nil {
			log.Println(err)
			return false, -1
		}

		id, err := res.LastInsertId() // id of new chat

		if err != nil {
			log.Println(err)
			return false, -1
		}

		_, err = db.Exec(`--sql
				insert into chat_members (chat_id, user_id) values(?,?)`, id, userId) // adding second user to the chat members

		if err != nil {
			log.Println(err)
			return false, -1
		}

		_, err = db.Exec(`--sql
				insert into chat_members (chat_id, user_id) values(?,?)`, id, creatorId) // adding creator to the chat members

		if err != nil {
			log.Println(err)
			return false, -1
		}
		return true, int(id) // if chat created sucsesfully
	} else { // if group
		var users []string // group members ecxept creator
		err := json.Unmarshal(req.Data, &users)

		if err != nil {
			log.Println(err)
			return false, -1
		}

		res, err := db.Exec(`--sql
			INSERT INTO chats (chatname, is_group) VALUES (?, 1)`, req.Name) // creating a chat where req.Name = name of group

		if err != nil {
			log.Println(err)
			return false, -1
		}

		id, err := res.LastInsertId() // id of new group

		if err != nil {
			log.Println(err)
			return false, -1
		}

		for _, user := range users { // adding all the users to new chat
			if strings.EqualFold(user, creator) { // creator shouldnt be added with oter users like that
				continue
			}
			if strings.EqualFold(user, creator) || strings.EqualFold(user, "SYSTEM") {
				continue
			}
			var exist int

			err := db.QueryRow(`--sql
				SELECT EXISTS(SELECT 1 from users where name = ? COLLATE NOCASE)`, user).Scan(&exist) // checking existance of each user

			if err != nil {
				log.Println(err)
				return false, -1
			}

			if exist == 0 {
				continue // if user is not exist just skip him
			}

			var userId int

			err = db.QueryRow(`--sql
				SELECT id from users where name = ? COLLATE NOCASE`, user).Scan(&userId) // getting id of user to add him to group

			if err != nil {
				log.Println(err)
				return false, -1
			}

			_, err = db.Exec(`--sql
				insert into chat_members (chat_id, user_id) values(?,?)`, id, userId) // adding user to the group

			if err != nil {
				log.Println(err)
				return false, -1
			}
		}
		var creatorId int

		err = db.QueryRow(`--sql
			SELECT id from users where name = ? COLLATE NOCASE`, creator).Scan(&creatorId) // getting creator id

		if err != nil {
			log.Println(err)
			return false, -1
		}

		_, err = db.Exec(`--sql
			insert into chat_members (chat_id, user_id, is_admin) values(?,?,?)`, id, creatorId, true) // adding creator to the group

		if err != nil {
			log.Println(err)
			return false, -1
		}
		return true, int(id)
	}
}

func sendMsg(req *Packet, sender string) (int64, int64, []string, bool, bool) {
	var msgID int64

	var senderId int

	err := db.QueryRow(`--sql
		SELECT id from users where name = ? COLLATE NOCASE`, sender).Scan(&senderId) // searching id of sender

	if err != nil {
		log.Println(err)
		return -1, -1, nil, false, false
	}

	var ok int

	err = db.QueryRow(`--sql
		SELECT EXISTS(SELECT 1 from chat_members WHERE user_id = ? AND chat_id = ?)`, senderId, req.ChatID).Scan(&ok)

	if err != nil {
		log.Println(err)
		return -1, -1, nil, false, false
	}

	if ok == 0 {
		return -1, -1, nil, false, false
	}
	var isGroupInt int

	err = db.QueryRow(`--sql
	select is_group from chats where id = ?`, req.ChatID).Scan(&isGroupInt)

	if err != nil {
		log.Println(err)
		return -1, -1, nil, false, false
	}

	isGroup := isGroupInt == 1

	res, err := db.Exec(`--sql
		insert into messages (chat_id, sender_id, msg) values (?,?,?)`, req.ChatID, senderId, req.Text)

	if err != nil {
		log.Println(err)
		return -1, -1, nil, false, false
	}

	msgID, err = res.LastInsertId()

	if err != nil {
		log.Println("cannot get last insert id:", err)
		return -1, -1, nil, false, false
	}

	rows, err := db.Query(`--sql
        SELECT u.name FROM users u
        JOIN chat_members cm ON cm.user_id = u.id
        WHERE cm.chat_id = ? AND u.name != ?
		`, req.ChatID, sender)

	if err != nil {
		log.Println("broadcast query error:", err)
		return -1, -1, nil, false, false
	}

	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			log.Println("scan error:", err)
			continue
		}
		names = append(names, name)
	}

	return int64(req.ChatID), msgID, names, isGroup, true
}

func getChats(sender string) ([]ChatFormat, bool) {
	var userId int

	err := db.QueryRow(`--sql
	select id from users where name = ? COLLATE NOCASE`, sender).Scan(&userId)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	data, err := db.Query(`--sql
	SELECT c.id,
	CASE 
		WHEN c.is_group = 0 THEN 
			COALESCE(
				(SELECT custom_name FROM custom_names WHERE owner_id = ? AND target_id = 
					(SELECT cm2.user_id FROM chat_members cm2 WHERE cm2.chat_id = c.id AND cm2.user_id != ? LIMIT 1)),
				(SELECT u.name FROM users u JOIN chat_members cm2 ON cm2.user_id = u.id WHERE cm2.chat_id = c.id AND u.id != ? LIMIT 1)
			)
		ELSE c.chatname 
	END AS name,
	CASE WHEN c.is_group = 0 THEN 
		(SELECT u.name FROM users u JOIN chat_members cm2 ON cm2.user_id = u.id WHERE cm2.chat_id = c.id AND u.id != ? LIMIT 1)
	ELSE '' END AS peer_name,
	c.is_group,
	(SELECT COUNT(*) FROM messages m WHERE m.chat_id = c.id AND m.is_read = 0 AND m.sender_id != ?) AS unread_count,
	COALESCE((SELECT created_at FROM messages WHERE chat_id = c.id ORDER BY id DESC LIMIT 1), c.created_at) AS last_used,
	COALESCE((SELECT msg FROM messages WHERE chat_id = c.id ORDER BY id DESC LIMIT 1), '') AS last_msg,
	COALESCE((SELECT u.name FROM messages m JOIN users u ON u.id = m.sender_id WHERE m.chat_id = c.id ORDER BY m.id DESC LIMIT 1), '') AS last_msg_sender,
	COALESCE((SELECT is_read FROM messages WHERE chat_id = c.id ORDER BY id DESC LIMIT 1), 1) AS last_msg_is_read
	FROM chats c
	JOIN chat_members cm ON cm.chat_id = c.id
	WHERE cm.user_id = ?
	ORDER BY last_used DESC`,
		userId, userId, userId, userId, userId, userId)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	defer data.Close()

	var results []ChatFormat

	for data.Next() {
		var c ChatFormat
		var isGroupInt int
		if err := data.Scan(&c.ID, &c.ChatName, &c.PeerName, &isGroupInt, &c.Unread,
			&c.LastUsed, &c.LastMsg, &c.LastMsgSender, &c.LastMsgIsRead); err != nil {
			log.Println("scan error:", err)
			continue
		}
		c.IsGroup = isGroupInt == 1
		results = append(results, c)

		if err := data.Err(); err != nil {
			log.Println("rows error:", err)
			return nil, false
		}
	}

	return results, true
}

func getHistory(req *Packet, sender string) ([]HistoryFormat, bool) {
	var userId int

	err := db.QueryRow(`--sql
	select id from users where name = ? COLLATE NOCASE`, sender).Scan(&userId)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	var isMember int

	err = db.QueryRow(`--sql
    SELECT EXISTS(SELECT 1 FROM chat_members WHERE chat_id = ? AND user_id = ?)
	`, req.ChatID, userId).Scan(&isMember)

	if err != nil {
		log.Println(err)
		return nil, false
	}
	if isMember != 1 {
		log.Println("user not in chat:", req.ChatID)
		return nil, false
	}

	var data *sql.Rows

	if req.BeforeID == 0 {
		data, err = db.Query(`--sql
		SELECT m.id, m.msg, m.created_at, u.name, m.is_read, m.is_edited, COALESCE(fwd.name, '') from messages m
		JOIN users u ON u.id = m.sender_id
		LEFT JOIN users fwd ON fwd.id = m.forwarded_from
		where m.chat_id = ?
		ORDER BY m.id DESC
		LIMIT 101`, req.ChatID)

		if err != nil {
			log.Println(err)
			return nil, false
		}
	} else {
		data, err = db.Query(`--sql
		SELECT m.id, m.msg, m.created_at, u.name, m.is_read, m.is_edited, COALESCE(fwd.name, '')  from messages m
		JOIN users u ON u.id = m.sender_id
		LEFT JOIN users fwd ON fwd.id = m.forwarded_from
		where m.chat_id = ? and m.id < ?
		ORDER BY m.id DESC
		LIMIT 101`, req.ChatID, req.BeforeID)

		if err != nil {
			log.Println(err)
			return nil, false
		}
	}
	defer data.Close()

	var results []HistoryFormat

	for data.Next() {
		var c HistoryFormat
		if err := data.Scan(&c.Id, &c.Message, &c.Time, &c.Sender, &c.IsRead, &c.IsEdited, &c.ForwardedFrom); err != nil {
			log.Println("scan error:", err)
			continue
		}
		results = append(results, c)
	}

	if err := data.Err(); err != nil {
		log.Println("rows error:", err)
		return nil, false
	}

	for i, j := 0, len(results)-1; i < j; i, j = i+1, j-1 { // reverse the slice
		results[i], results[j] = results[j], results[i]
	}

	return results, true
}

func generateToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func addToken(name string) (string, error) {
	var userId int

	err := db.QueryRow(`--sql
	SELECT id FROM users WHERE name = ? COLLATE NOCASE`, name).Scan(&userId)

	if err != nil {
		log.Println(err)
		return "", err
	}

	token := generateToken()

	hash := sha256.Sum256([]byte(token))
	hashStr := hex.EncodeToString(hash[:])

	_, err = db.Exec(`--sql
	INSERT INTO sessions (token, user_id) VALUES (?,?)`, hashStr, userId)

	if err != nil {
		log.Println(err)
		return "", err
	}

	return token, nil
}

func authCheck(token string) (string, bool) {
	var name string

	hash := sha256.Sum256([]byte(token))
	hashStr := hex.EncodeToString(hash[:])

	err := db.QueryRow(`--sql
        SELECT u.name FROM sessions s
        JOIN users u ON u.id = s.user_id
        WHERE s.token = ?
    `, hashStr).Scan(&name)

	if err != nil {
		return "", false
	}

	return name, true
}

func updateToken(token string) bool {
	hash := sha256.Sum256([]byte(token))
	hashStr := hex.EncodeToString(hash[:])

	_, err := db.Exec(`--sql
	UPDATE sessions SET last_used = CURRENT_TIMESTAMP WHERE token = ?`, hashStr)

	if err != nil {
		log.Println(err)
		return false
	}

	return true
}

func delMsg(name string, req *Packet) ([]string, bool, bool) {
	var ok int
	err := db.QueryRow(`--sql
	SELECT EXISTS
	(SELECT 1 FROM chat_members c 
	JOIN users u ON u.id = c.user_id
	WHERE u.name = ? COLLATE NOCASE AND c.chat_id = ?)`, name, req.ChatID).Scan(&ok)

	if err != nil {
		log.Println(err)
		return nil, false, false
	}

	if ok == 0 {
		return nil, false, false
	}

	var isGroup bool
	var isAdmin bool
	err = db.QueryRow(`--sql
		SELECT c.is_group, cm.is_admin 
		from chats c JOIN chat_members cm ON
		c.id = cm.chat_id
		WHERE c.id = ? AND cm.user_id = 
		(SELECT id FROM users WHERE name = ? COLLATE NOCASE)`, req.ChatID, name).Scan(&isGroup, &isAdmin)

	if err != nil {
		log.Println(err)
		return nil, false, false
	}

	if isGroup && isAdmin {
		users, err := db.Query(`--sql
			SELECT u.name FROM users u
			JOIN chat_members cm ON
			u.id = cm.user_id 
			WHERE cm.chat_id = ? AND u.name != ? COLLATE NOCASE`, req.ChatID, name)

		if err != nil {
			log.Println(err)
			return nil, false, false
		}

		defer users.Close()

		var groupMem []string
		for users.Next() {
			var u string
			if err := users.Scan(&u); err != nil {
				log.Println("scan error:", err)
				continue
			}
			groupMem = append(groupMem, u)
		}

		res, err := db.Exec(`--sql
			DELETE from messages where id = ? AND chat_id = ?`, req.MsgId, req.ChatID)

		if err != nil {
			log.Println(err)
			return nil, false, false
		}

		rows, err := res.RowsAffected()
		if err != nil {
			log.Println("rows affected error:", err)
			return nil, false, false
		}

		if rows == 0 {
			log.Println("no rows deleted, possibly wrong ID or permissions")
			return nil, false, false
		}

		return groupMem, true, true

	} else {
		if isGroup {
			users, err := db.Query(`--sql
				SELECT u.name FROM users u
				JOIN chat_members cm ON
				u.id = cm.user_id 
				WHERE cm.chat_id = ? AND u.name != ? COLLATE NOCASE`, req.ChatID, name)

			if err != nil {
				log.Println(err)
				return nil, false, false
			}

			defer users.Close()

			var groupMem []string
			for users.Next() {
				var u string
				if err := users.Scan(&u); err != nil {
					log.Println("scan error:", err)
					continue
				}
				groupMem = append(groupMem, u)
			}

			res, err := db.Exec(`--sql
				DELETE FROM messages 
				WHERE id = ? AND sender_id =
				(SELECT id FROM users WHERE name = ? COLLATE NOCASE)`, req.MsgId, name)

			if err != nil {
				log.Println(err)
				var a []string
				return a, false, false
			}

			rows, err := res.RowsAffected()
			if err != nil {
				log.Println("rows affected error:", err)
				return nil, false, false
			}

			if rows == 0 {
				log.Println("no rows deleted, possibly wrong ID or permissions")
				return nil, false, false
			}

			return groupMem, true, true
		} else {
			var user string

			err = db.QueryRow(`--sql
				SELECT u.name from users u 
				JOIN chat_members cm ON u.id = cm.user_id
				WHERE cm.chat_id = ? AND u.name != ? COLLATE NOCASE`, req.ChatID, name).Scan(&user)

			if err != nil {
				log.Println(err)
				return nil, false, false
			}

			res, err := db.Exec(`--sql
				DELETE from messages where id = ? AND chat_id = ?`, req.MsgId, req.ChatID)

			if err != nil {
				log.Println(err)
				return nil, false, false
			}

			rows, err := res.RowsAffected()
			if err != nil {
				log.Println("rows affected error:", err)
				return nil, false, false
			}

			if rows == 0 {
				log.Println("no rows deleted, possibly wrong ID or permissions")
				return nil, false, false
			}

			oneUser := make([]string, 0, 1)
			oneUser = append(oneUser, user)

			return oneUser, false, true
		}
	}
}

func chatRead(name string, req *Packet) ([]string, bool) {
	var ok int
	err := db.QueryRow(`--sql
	SELECT EXISTS
	(SELECT 1 FROM chat_members c 
	JOIN users u ON u.id = c.user_id
	WHERE u.name = ? COLLATE NOCASE AND c.chat_id = ?)`, name, req.ChatID).Scan(&ok)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	if ok == 0 {
		return nil, false
	}

	_, err = db.Exec(`--sql
			UPDATE messages 
			SET is_read = 1 
			WHERE chat_id = ? 
			AND is_read = 0 
			AND sender_id != (SELECT id FROM users WHERE name = ? COLLATE NOCASE)`,
		req.ChatID, name)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	users, err := db.Query(`--sql
			SELECT u.name FROM users u
			JOIN chat_members cm ON
			u.id = cm.user_id 
			WHERE cm.chat_id = ? AND u.name != ? COLLATE NOCASE`, req.ChatID, name)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	defer users.Close()

	var groupMem []string
	for users.Next() {
		var u string
		if err := users.Scan(&u); err != nil {
			log.Println("scan error:", err)
			continue
		}
		groupMem = append(groupMem, u)
	}
	return groupMem, true

}

func savePushSub(name string, subJSON string) bool {
	_, err := db.Exec(`--sql
		INSERT OR REPLACE INTO push_subscriptions (user_id, subscription) 
		VALUES ((SELECT id FROM users WHERE name = ? COLLATE NOCASE), ?)`, name, subJSON)

	if err != nil {
		log.Println("savePushSub error:", err)
		return false
	}
	return true
}

func getPushSub(name string) (string, bool) {
	var sub string

	err := db.QueryRow(`--sql
		SELECT subscription FROM push_subscriptions 
		WHERE user_id = (SELECT id FROM users WHERE name = ? COLLATE NOCASE)`, name).Scan(&sub)

	if err != nil {
		return "", false
	}
	return sub, true
}

func delChat(name string, req *Packet) ([]string, bool, bool) {
	var ok int
	err := db.QueryRow(`--sql
	SELECT EXISTS
	(SELECT 1 FROM chat_members c 
	JOIN users u ON u.id = c.user_id
	WHERE u.name = ? COLLATE NOCASE AND c.chat_id = ?)`, name, req.ChatID).Scan(&ok)

	if err != nil {
		log.Println(err)
		return nil, false, false
	}

	if ok == 0 {
		log.Println("user not in chat:", req.ChatID)
		return nil, false, false
	}

	var isGroup bool

	err = db.QueryRow(`--sql
		SELECT is_group from chats WHERE id = ?`, req.ChatID).Scan(&isGroup)

	if err != nil {
		log.Println(err)
		return nil, false, false
	}

	if isGroup {
		users, err := db.Query(`--sql
			SELECT u.name FROM users u
			JOIN chat_members cm ON
			u.id = cm.user_id 
			WHERE cm.chat_id = ? AND u.name != ? COLLATE NOCASE`, req.ChatID, name)

		if err != nil {
			log.Println(err)
			return nil, false, false
		}

		defer users.Close()

		var groupMem []string
		for users.Next() {
			var u string
			if err := users.Scan(&u); err != nil {
				log.Println("scan error:", err)
				continue
			}
			groupMem = append(groupMem, u)
		}

		res, err := db.Exec(`--sql
			delete from chat_members where chat_id = ? and user_id =
			(SELECT id from users where name = ? COLLATE NOCASE)`, req.ChatID, name)

		if err != nil {
			log.Println(err)
			return nil, false, false
		}

		rows, err := res.RowsAffected()
		if err != nil {
			log.Println("rows affected error:", err)
			return nil, false, false
		}

		if rows == 0 {
			log.Println("no rows deleted, possibly wrong ID or permissions")
			return nil, false, false
		}

		var exist int

		err = db.QueryRow(`--sql
			SELECT EXISTS(SELECT 1 from chat_members WHERE chat_id = ?)`, req.ChatID).Scan(&exist)

		if exist != 1 {
			_, err = db.Exec(`--sql
				delete from messages where chat_id = ?`, req.ChatID)

			if err != nil {
				log.Println(err)
				return nil, false, false
			}

			_, err = db.Exec(`--sql
				delete from chats where id = ?`, req.ChatID)

			if err != nil {
				log.Println(err)
				return nil, false, false
			}
		}

		return groupMem, true, true
	} else {
		var user string

		err = db.QueryRow(`--sql
				SELECT u.name from users u 
				JOIN chat_members cm ON u.id = cm.user_id
				WHERE cm.chat_id = ? AND u.name != ? COLLATE NOCASE`, req.ChatID, name).Scan(&user)

		if err != nil {
			log.Println(err)
			return nil, false, false
		}

		res, err := db.Exec(`--sql
				DELETE FROM chat_members WHERE chat_id = ?`, req.ChatID)

		if err != nil {
			log.Println(err)
			return nil, false, false
		}

		rows, err := res.RowsAffected()
		if err != nil {
			log.Println("rows affected error:", err)
			return nil, false, false
		}

		if rows == 0 {
			log.Println("no rows deleted, possibly wrong ID or permissions")
			return nil, false, false
		}

		_, err = db.Exec(`--sql
				delete from messages where chat_id = ?`, req.ChatID)

		if err != nil {
			log.Println(err)
			return nil, false, false
		}

		_, err = db.Exec(`--sql
				delete from chats where id = ?`, req.ChatID)

		if err != nil {
			log.Println(err)
			return nil, false, false
		}

		oneUser := make([]string, 0, 1)
		oneUser = append(oneUser, user)

		return oneUser, false, true
	}

}

func addSystemMessage(chatID int, text string) (int64, bool) {
	res, err := db.Exec(`--sql
		INSERT INTO messages (chat_id, sender_id, msg) VALUES (?, 200, ?)`, chatID, text)

	if err != nil {
		log.Println("addSystemMessage error:", err)
		return -1, false
	}

	msgID, err := res.LastInsertId()
	if err != nil {
		log.Println("addSystemMessage LastInsertId error:", err)
		return -1, false
	}

	return msgID, true
}

func getGroupMembers(name string, req *Packet) ([]string, bool) {
	var ok int
	err := db.QueryRow(`--sql
		SELECT EXISTS
		(SELECT 1 FROM chat_members c 
		JOIN users u ON u.id = c.user_id
		WHERE u.name = ? COLLATE NOCASE AND c.chat_id = ?)`, name, req.ChatID).Scan(&ok)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	if ok == 0 {
		return nil, false
	}

	users, err := db.Query(`--sql
		SELECT u.name FROM users u
		JOIN chat_members cm ON
		u.id = cm.user_id 
		WHERE cm.chat_id = ?`, req.ChatID)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	defer users.Close()

	var groupMem []string
	for users.Next() {
		var u string
		if err := users.Scan(&u); err != nil {
			log.Println("scan error:", err)
			continue
		}
		groupMem = append(groupMem, u)
	}

	if err := users.Err(); err != nil {
		log.Println("rows error:", err)
		return nil, false
	}

	return groupMem, true
}

func makeCustomName(name string, req *Packet) bool {
	if req.Name == "" {
		return false
	}

	var isGroup int

	err := db.QueryRow(`--sql
	select is_group from chats where id = ?`, req.ChatID).Scan(&isGroup)

	if err != nil {
		log.Println(err)
		return false
	}

	if isGroup == 1 {
		return false
	}

	var userId int

	err = db.QueryRow(`--sql
	select id from users where name = ? COLLATE NOCASE`, name).Scan(&userId)

	if err != nil {
		log.Println(err)
		return false
	}

	var ok int

	err = db.QueryRow(`--sql
	SELECT EXISTS(SELECT 1 FROM chat_members
	WHERE chat_id = ? AND user_id = ?)`, req.ChatID, userId).Scan(&ok)

	if err != nil {
		log.Println(err)
		return false
	}

	if ok == 0 {
		return false
	}

	var targetId int

	err = db.QueryRow(`--sql
	select user_id from chat_members where chat_id = ? and user_id != ?`,
		req.ChatID, userId).Scan(&targetId)

	if err != nil {
		log.Println(err)
		return false
	}

	_, err = db.Exec(`--sql
	INSERT INTO custom_names (owner_id, target_id, custom_name) 
	VALUES (?, ?, ?)
	ON CONFLICT(owner_id, target_id) DO UPDATE SET 
	custom_name = excluded.custom_name`,
		userId, targetId, req.Name)

	if err != nil {
		log.Println(err)
		return false
	}

	return true
}

func delCustomName(name string, req *Packet) bool {
	var userId int

	err := db.QueryRow(`--sql
	select id from users where name = ? COLLATE NOCASE`, name).Scan(&userId)

	if err != nil {
		log.Println(err)
		return false
	}

	var isGroup int
	err = db.QueryRow(`--sql
	select is_group from chats where id = ?`, req.ChatID).Scan(&isGroup)
	if err != nil || isGroup == 1 {
		return false
	}

	var ok int

	err = db.QueryRow(`--sql
	SELECT EXISTS(SELECT 1 FROM chat_members
	WHERE chat_id = ? AND user_id = ?)`, req.ChatID, userId).Scan(&ok)

	if err != nil {
		log.Println(err)
		return false
	}

	if ok == 0 {
		return false
	}

	var targetId int

	err = db.QueryRow(`--sql
	select user_id from chat_members where chat_id = ? and user_id != ?`,
		req.ChatID, userId).Scan(&targetId)

	if err != nil {
		log.Println(err)
		return false
	}

	_, err = db.Exec(`--sql
	DELETE FROM custom_names WHERE owner_id = ? AND target_id = ?`,
		userId, targetId)

	if err != nil {
		log.Println(err)
		return false
	}

	return true
}

func editMsg(name string, req *Packet) ([]string, bool, bool) {
	if req.Text == "" {
		return nil, false, false
	}

	var userId int

	err := db.QueryRow(`--sql
	select id from users where name = ? COLLATE NOCASE`, name).Scan(&userId)

	if err != nil {
		log.Println(err)
		return nil, false, false
	}

	var ok int

	err = db.QueryRow(`--sql
	SELECT EXISTS(
    SELECT 1 FROM messages m 
    JOIN chat_members cm ON m.chat_id = cm.chat_id AND m.sender_id = cm.user_id
    WHERE m.id = ? AND m.sender_id = ? AND m.chat_id = ? AND m.forwarded_from IS NULL
		)`, req.MsgId, userId, req.ChatID).Scan(&ok)

	if err != nil {
		log.Println(err)
		return nil, false, false
	}

	if ok == 0 {
		return nil, false, false
	}

	res, err := db.Exec(`--sql
    UPDATE messages 
    SET msg = ?, is_edited = 1 
    WHERE id = ? AND sender_id = ?`, req.Text, req.MsgId, userId)

	if err != nil {
		log.Println(err)
		return nil, false, false
	}

	rows, err := res.RowsAffected()
	if err != nil || rows == 0 {
		return nil, false, false
	}

	var isGroupInt int

	err = db.QueryRow(`--sql
	SELECT is_group FROM chats WHERE id = ?`, req.ChatID).Scan(&isGroupInt)

	if err != nil {
		log.Println(err)
		return nil, false, false
	}

	users, err := db.Query(`--sql
		SELECT u.name FROM users u
		JOIN chat_members cm ON
		u.id = cm.user_id 
		WHERE cm.chat_id = ? AND u.name != ? COLLATE NOCASE`, req.ChatID, name)

	if err != nil {
		log.Println(err)
		return nil, false, false
	}

	defer users.Close()

	var groupMem []string
	for users.Next() {
		var u string
		if err := users.Scan(&u); err != nil {
			log.Println("scan error:", err)
			continue
		}
		groupMem = append(groupMem, u)
	}

	var isGroup bool

	if isGroupInt == 1 {
		isGroup = true
	} else {
		isGroup = false
	}

	return groupMem, isGroup, true
}

func getCustomNames(name string) (map[string]string, bool) {
	res := make(map[string]string)

	rows, err := db.Query(`--sql
		SELECT u.name, cn.custom_name 
		FROM custom_names cn
		JOIN users u ON u.id = cn.target_id
		JOIN users owner ON owner.id = cn.owner_id
		WHERE owner.name = ? COLLATE NOCASE`, name)

	if err != nil {
		return nil, false
	}
	defer rows.Close()

	for rows.Next() {
		var targetName, customName string
		if err := rows.Scan(&targetName, &customName); err == nil {
			res[targetName] = customName
		}
	}

	if err := rows.Err(); err != nil {
		log.Println("rows error:", err)
		return nil, false
	}

	return res, true
}

func forwardMsg(name string, req *Packet) ([]string, HistoryFormat, bool, bool) {
	var userId int

	err := db.QueryRow(`--sql
	select id from users where name = ? COLLATE NOCASE`, name).Scan(&userId)

	var er HistoryFormat
	er = HistoryFormat{Id: -1}

	if err != nil {
		log.Println(err)
		return nil, er, false, false
	}

	var ok int

	err = db.QueryRow(`--sql
	SELECT EXISTS(
		SELECT 1 FROM messages m 
		JOIN chat_members cm ON m.chat_id = cm.chat_id 
		WHERE m.id = ? AND cm.user_id = ?
	)`, req.ForwardMsgId, userId).Scan(&ok)

	if err != nil {
		log.Println(err)
		return nil, er, false, false
	}

	if ok == 0 {
		return nil, er, false, false
	}

	err = db.QueryRow(`--sql
	SELECT EXISTS(SELECT 1 FROM chat_members where chat_id = ? AND user_id = ?)`,
		req.ChatID, userId).Scan(&ok)

	if err != nil {
		log.Println(err)
		return nil, er, false, false
	}

	if ok == 0 {
		return nil, er, false, false
	}

	res, err := db.Exec(`--sql
		INSERT INTO messages (chat_id, sender_id, msg, forwarded_from)
		SELECT ?, ?, m.msg, COALESCE(m.forwarded_from, m.sender_id)
		FROM messages m
		WHERE m.id = ?`,
		req.ChatID, userId, req.ForwardMsgId)

	if err != nil {
		log.Println("forward insert error:", err)
		return nil, er, false, false
	}

	msgID, err := res.LastInsertId()

	if err != nil {
		log.Println("fetch orig msg error:", err)
		return nil, er, false, false
	}

	var origMsg string
	var origSenderName string

	err = db.QueryRow(`--sql
    SELECT m.msg, u.name 
    FROM messages m 
    JOIN users u ON u.id = COALESCE(m.forwarded_from, m.sender_id)
    WHERE m.id = ?`, req.ForwardMsgId).Scan(&origMsg, &origSenderName)

	if err != nil {
		log.Println("fetch orig msg error:", err)
		return nil, er, false, false
	}

	msg := HistoryFormat{
		Id:            int(msgID),
		Message:       origMsg,
		Time:          time.Now().UTC().Format("2006-01-02 15:04:05"),
		Sender:        name,
		IsRead:        false,
		IsEdited:      false,
		ForwardedFrom: origSenderName,
	}

	var isGroupInt int

	err = db.QueryRow(`--sql
	SELECT is_group FROM chats WHERE id = ?`, req.ChatID).Scan(&isGroupInt)
	if err != nil {
		return nil, er, false, false
	}
	isGroup := isGroupInt == 1

	users, err := db.Query(`--sql
		SELECT u.name FROM users u
		JOIN chat_members cm ON u.id = cm.user_id 
		WHERE cm.chat_id = ? AND u.name != ? COLLATE NOCASE`, req.ChatID, name)
	if err != nil {
		return nil, er, false, false
	}
	defer users.Close()

	var groupMem []string

	for users.Next() {
		var u string
		if err := users.Scan(&u); err != nil {
			continue
		}
		groupMem = append(groupMem, u)
	}

	return groupMem, msg, isGroup, true
}

func makeContact(name string, req *Packet) bool {
	if req.Name == "" {
		return false
	}

	if strings.EqualFold(req.Name, name) {
		return false
	}

	var isExistInt int

	err := db.QueryRow(`--sql
	select exists(select 1 from users where name = ? COLLATE NOCASE)`, req.Name).Scan(&isExistInt)

	if err != nil {
		log.Println(err)
		return false
	}

	isExist := isExistInt == 1

	if !isExist {
		return false
	}

	var userId int

	err = db.QueryRow(`--sql
	select id from users where name = ? COLLATE NOCASE`, name).Scan(&userId)

	if err != nil {
		log.Println(err)
		return false
	}

	var targetId int

	err = db.QueryRow(`--sql
	select id from users where name = ? COLLATE NOCASE`,
		req.Name).Scan(&targetId)

	if err != nil {
		log.Println(err)
		return false
	}

	_, err = db.Exec(`--sql
	INSERT INTO contacts (user_id, target_id) 
	VALUES (?, ?)`, userId, targetId)

	if err != nil {
		log.Println(err)
		return false
	}

	return true
}

func delContact(name string, req *Packet) bool {
	if req.Name == "" {
		return false
	}

	var isExistInt int

	err := db.QueryRow(`--sql
	select exists(select 1 from users where name = ? COLLATE NOCASE)`, req.Name).Scan(&isExistInt)

	if err != nil {
		log.Println(err)
		return false
	}

	isExist := isExistInt == 1

	if !isExist {
		return false
	}

	var userId int

	err = db.QueryRow(`--sql
	select id from users where name = ? COLLATE NOCASE`, name).Scan(&userId)

	if err != nil {
		log.Println(err)
		return false
	}

	var targetId int

	err = db.QueryRow(`--sql
	select id from users where name = ? COLLATE NOCASE`, req.Name).Scan(&targetId)

	if err != nil {
		log.Println(err)
		return false
	}

	_, err = db.Exec(`--sql
	DELETE FROM contacts WHERE user_id = ? AND target_id = ?`,
		userId, targetId)

	if err != nil {
		log.Println(err)
		return false
	}

	return true
}

func getContacts(name string) ([]string, bool) {
	var userId int

	err := db.QueryRow(`--sql
	select id from users where name = ? COLLATE NOCASE`, name).Scan(&userId)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	res := make([]string, 0, 20)

	rows, err := db.Query(`--sql
	SELECT u.name FROM users u 
	JOIN contacts c ON u.id = c.target_id
	WHERE c.user_id = ?`, userId)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	defer rows.Close()

	for rows.Next() {
		var contact string
		if err := rows.Scan(&contact); err == nil {
			res = append(res, contact)
		}
	}

	if err := rows.Err(); err != nil {
		log.Println("rows error:", err)
		return nil, false
	}

	return res, true
}

func addUser(name string, req *Packet) ([]string, bool) {
	if strings.EqualFold(req.Name, "SYSTEM") {
		return nil, false
	}

	var isAdmin int

	err := db.QueryRow(`--sql
	SELECT is_admin from chat_members where chat_id = ? AND
	user_id = (select id from users where name = ? COLLATE NOCASE)`,
		req.ChatID, name).Scan(&isAdmin)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	if isAdmin == 0 {
		return nil, false
	}

	_, err = db.Exec(`--sql
	insert into chat_members (chat_id, user_id) values(?,
	(select id from users where name = ? COLLATE NOCASE))`, req.ChatID, req.Name)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	rows, err := db.Query(`--sql
		SELECT u.name FROM users u 
		JOIN chat_members c ON
		u.id = c.user_id
		WHERE c.chat_id = ?`, req.ChatID)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	defer rows.Close()

	var groupMem []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			log.Println("scan error:", err)
			continue
		}
		groupMem = append(groupMem, u)
	}

	if err := rows.Err(); err != nil {
		log.Println("rows error:", err)
		return nil, false
	}

	return groupMem, true
}

func delUser(name string, req *Packet) ([]string, bool) {
	if strings.EqualFold(req.Name, "SYSTEM") {
		return nil, false
	}

	if strings.EqualFold(req.Name, name) {
		return nil, false
	}

	var isAdmin int

	err := db.QueryRow(`--sql
	SELECT is_admin from chat_members where chat_id = ? AND 
	user_id = (select id from users where name = ? COLLATE NOCASE)`,
		req.ChatID, name).Scan(&isAdmin)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	if isAdmin == 0 {
		return nil, false
	}

	res, err := db.Exec(`--sql
	delete from chat_members where chat_id = ? AND
	user_id = (select id from users where name = ? COLLATE NOCASE)`, req.ChatID, req.Name)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, false
	}

	rows, err := db.Query(`--sql
		SELECT u.name FROM users u 
		JOIN chat_members c ON
		u.id = c.user_id
		WHERE c.chat_id = ?`, req.ChatID)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	defer rows.Close()

	var groupMem []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			log.Println("scan error:", err)
			continue
		}
		groupMem = append(groupMem, u)
	}

	if err := rows.Err(); err != nil {
		log.Println("rows error:", err)
		return nil, false
	}

	return groupMem, true
}

func renameGroup(name string, req *Packet) ([]string, bool) {
	var isAdmin int

	err := db.QueryRow(`--sql
	SELECT is_admin from chat_members where chat_id = ? AND 
	user_id = (select id from users where name = ? COLLATE NOCASE)`,
		req.ChatID, name).Scan(&isAdmin)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	if isAdmin == 0 {
		return nil, false
	}

	_, err = db.Exec(`--sql
	UPDATE chats SET chatname = ? WHERE id = ? AND is_group = 1`, req.Name, req.ChatID)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	rows, err := db.Query(`--sql
		SELECT u.name FROM users u 
		JOIN chat_members c ON
		u.id = c.user_id
		WHERE c.chat_id = ?`, req.ChatID)

	if err != nil {
		log.Println(err)
		return nil, false
	}

	defer rows.Close()

	var groupMem []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			log.Println("scan error:", err)
			continue
		}
		groupMem = append(groupMem, u)
	}

	if err := rows.Err(); err != nil {
		log.Println("rows error:", err)
		return nil, false
	}

	return groupMem, true
}

func isAdmin(name string, req *Packet) (bool, bool) {
	var isAdm int

	err := db.QueryRow(`--sql
	SELECT is_admin from chat_members where chat_id = ? AND 
	user_id = (select id from users where name = ? COLLATE NOCASE)`,
		req.ChatID, name).Scan(&isAdm)

	if err != nil {
		log.Println(err)
		return false, false
	}

	if isAdm == 0 {
		return true, false
	}

	return true, true
}
