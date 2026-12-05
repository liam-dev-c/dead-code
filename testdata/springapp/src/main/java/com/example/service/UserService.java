package com.example.service;

import com.example.dto.UserDto;
import com.example.events.UserCreated;
import com.example.mapper.UserMapper;
import com.example.repo.UserRepository;
import java.time.Clock;
import lombok.extern.slf4j.Slf4j;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.context.event.EventListener;
import org.springframework.scheduling.annotation.Scheduled;
import org.springframework.stereotype.Service;

@Slf4j
@Service
public class UserService {
    @Autowired
    private UserRepository repo;

    @Autowired
    private Clock clock; // dead:high

    public UserDto find(long id) {
        log.info("find {}", id);
        return repo.findById(id).map(UserMapper::toDto).orElseThrow();
    }

    public void unusedPublic() { // dead
        legacyHelper();
    }

    private void legacyHelper() { // dead
        new LegacyFormatter().format();
    }

    @Scheduled(fixedRate = 1000)
    void cleanup() {
        Cleaner.clean();
    }

    @EventListener
    public void onUserCreated(UserCreated event) {
        log.info("created {}", event.id());
    }
}
